// Package server richtet den Server zuhause ein und betreibt ihn.
package server

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"heimvpn/internal/profile"
)

const DefaultStatePath = "/etc/heimvpn/server.json"

type Client struct {
	Name     string `json:"name"`
	UUID     string `json:"uuid"`
	Password string `json:"password"`
}

// State ist alles, was der Server dauerhaft speichert. Die Datei enthält private Schlüssel.
type State struct {
	Host       string   `json:"host"`        // Adresse, unter der Clients den Server erreichen
	PublicPort uint16   `json:"public_port"` // Port am Router
	ListenPort uint16   `json:"listen_port"` // Port auf diesem Rechner
	SNI        string   `json:"sni"`         // Webseite, als die sich der Server ausgibt
	PrivateKey string   `json:"private_key"`
	ShortID    string   `json:"short_id"`
	CertPEM    string   `json:"cert_pem"`
	KeyPEM     string   `json:"key_pem"`
	Clients    []Client `json:"clients"`
}

func NewState(host, sni string, publicPort, listenPort uint16) (*State, error) {
	// Ein Doppelpunkt gehört nur in IPv6-Adressen, sonst ist es ein versehentlich angehängter Port.
	if host == "" || strings.ContainsAny(host, "/ \t[]@") || strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return nil, fmt.Errorf("ungültige Server-Adresse %q, erwartet wird nur ein Name oder eine IP, ohne Port", host)
	}
	if sni == "" || strings.ContainsAny(sni, "/: \t") {
		return nil, fmt.Errorf("ungültige Tarn-Webseite %q, erwartet wird nur der Name, z. B. www.example.com", sni)
	}
	if publicPort == 0 || listenPort == 0 {
		return nil, errors.New("Port 0 ist nicht erlaubt")
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	certPEM, keyPEM, err := selfSigned(sni)
	if err != nil {
		return nil, err
	}
	return &State{
		Host: host, PublicPort: publicPort, ListenPort: listenPort, SNI: sni,
		PrivateKey: base64.RawURLEncoding.EncodeToString(key.Bytes()),
		ShortID:    hex.EncodeToString(randomBytes(8)),
		CertPEM:    certPEM, KeyPEM: keyPEM,
	}, nil
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // schlägt seit Go 1.24 nie fehl
	return b
}

func newUUID() string {
	b := randomBytes(16)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// selfSigned erzeugt ein Zertifikat für den HTTP/3-Weg. ECDSA, weil Chrome kein Ed25519 anbietet.
func selfSigned(name string) (certPEM, keyPEM string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	template := &x509.Certificate{
		SerialNumber: new(big.Int).SetBytes(randomBytes(16)),
		Subject:      pkix.Name{CommonName: name},
		DNSNames:     []string{name},
		NotBefore:    time.Now().Add(-24 * time.Hour),
		NotAfter:     time.Now().AddDate(20, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})), nil
}

func (s *State) find(name string) int {
	for i, c := range s.Clients {
		if c.Name == name {
			return i
		}
	}
	return -1
}

func (s *State) AddClient(name string) error {
	if name == "" || strings.TrimSpace(name) != name {
		return errors.New("bitte einen Gerätenamen angeben")
	}
	if s.find(name) >= 0 {
		return fmt.Errorf("ein Gerät namens %q gibt es schon", name)
	}
	s.Clients = append(s.Clients, Client{
		Name: name, UUID: newUUID(), Password: base64.RawURLEncoding.EncodeToString(randomBytes(24)),
	})
	return nil
}

func (s *State) RemoveClient(name string) error {
	i := s.find(name)
	if i < 0 {
		return fmt.Errorf("ein Gerät namens %q gibt es nicht", name)
	}
	s.Clients = append(s.Clients[:i], s.Clients[i+1:]...)
	return nil
}

// Profile stellt den Zugang für ein Gerät zusammen.
func (s *State) Profile(name string) (*profile.Profile, error) {
	i := s.find(name)
	if i < 0 {
		return nil, fmt.Errorf("ein Gerät namens %q gibt es nicht", name)
	}
	rawKey, err := base64.RawURLEncoding.DecodeString(s.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("Schlüssel in der Server-Datei ist beschädigt: %w", err)
	}
	key, err := ecdh.X25519().NewPrivateKey(rawKey)
	if err != nil {
		return nil, fmt.Errorf("Schlüssel in der Server-Datei ist beschädigt: %w", err)
	}
	block, _ := pem.Decode([]byte(s.CertPEM))
	if block == nil {
		return nil, errors.New("Zertifikat in der Server-Datei ist beschädigt")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("Zertifikat in der Server-Datei ist beschädigt: %w", err)
	}
	pin := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	hash := sha256.Sum256(cert.Raw)

	p := profile.New(name)
	p.Host, p.TCPPort, p.UDPPort, p.SNI = s.Host, s.PublicPort, s.PublicPort, s.SNI
	p.UUID, p.Password = s.Clients[i].UUID, s.Clients[i].Password
	p.PublicKey = base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	p.ShortID = s.ShortID
	p.CertPin = base64.StdEncoding.EncodeToString(pin[:])
	p.CertHash = hex.EncodeToString(hash[:])
	return &p, p.Validate()
}

func LoadState(path string) (*State, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("%s ist beschädigt: %w", path, err)
	}
	return &s, nil
}

// Save hinterlässt auch bei Absturz oder Stromausfall entweder die alte oder die neue Datei.
func (s *State) Save(path string) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return replaceFile(path, append(raw, '\n'), 0o600)
}

// replaceFile schreibt erst eine Nachbardatei und tauscht sie dann aus. Die Rechte gelten unabhängig von der umask.
func replaceFile(path string, content []byte, mode os.FileMode) error {
	file, err := os.OpenFile(path+".neu", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	if err = errors.Join(err, file.Chmod(mode), file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(path+".neu", path)
}
