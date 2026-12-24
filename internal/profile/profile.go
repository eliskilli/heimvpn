// Package profile enthält alles, was ein Client über den Server wissen muss,
// und die Umwandlung in einen Link, den man einfügen kann.
package profile

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	LinkPrefix = "heimvpn://"
	version    = 1
)

// Profile ist der Zugang eines einzelnen Geräts.
type Profile struct {
	Version int    `json:"v"`
	Name    string `json:"name"`
	Host    string `json:"host"`
	TCPPort uint16 `json:"tcp"`
	UDPPort uint16 `json:"udp"`
	SNI     string `json:"sni"`

	UUID      string `json:"uuid"`
	PublicKey string `json:"pbk"`
	ShortID   string `json:"sid"`

	Password string `json:"pw"`
	CertPin  string `json:"pin"` // SHA-256 des Server-Schlüssels, Base64
}

func (p *Profile) Validate() error {
	if p.Version != version {
		return fmt.Errorf("Profil-Version %d wird nicht unterstützt, bitte beide Seiten auf denselben Stand bringen", p.Version)
	}
	for _, field := range []struct{ name, value string }{
		{"Name", p.Name}, {"Server-Adresse", p.Host}, {"Tarn-Webseite", p.SNI}, {"Kennung", p.UUID},
		{"Schlüssel", p.PublicKey}, {"Kurz-ID", p.ShortID}, {"Passwort", p.Password}, {"Zertifikat", p.CertPin},
	} {
		if field.value == "" {
			return fmt.Errorf("Profil ist unvollständig: %s fehlt", field.name)
		}
	}
	if p.TCPPort == 0 || p.UDPPort == 0 {
		return errors.New("Profil ist unvollständig: Port fehlt")
	}
	if id, err := hex.DecodeString(p.ShortID); err != nil || len(id) > 8 { // sing-box stürzt sonst ab
		return errors.New("der Link ist beschädigt: Kurz-ID ist ungültig")
	}
	return nil
}

func New(name string) Profile { return Profile{Version: version, Name: name} }

// Link macht aus dem Profil eine einzelne Zeile zum Kopieren.
func (p *Profile) Link() string {
	raw, err := json.Marshal(p)
	if err != nil {
		panic(err) // nur Strings und Zahlen, kann nicht fehlschlagen
	}
	return LinkPrefix + base64.RawURLEncoding.EncodeToString(raw)
}

// Parse liest einen Link. Leerzeichen und Umbrüche aus Chat-Programmen stören nicht.
func Parse(link string) (*Profile, error) {
	link = strings.Join(strings.Fields(link), "")
	body, ok := strings.CutPrefix(link, LinkPrefix)
	if !ok {
		return nil, errors.New("das ist kein HeimVPN-Link, er muss mit " + LinkPrefix + " beginnen")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(body, "="))
	if err != nil {
		return nil, errors.New("der Link ist beschädigt oder unvollständig kopiert")
	}
	var p Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errors.New("der Link ist beschädigt oder unvollständig kopiert")
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// AppLink ist der Zugang für fertige Handy-Apps. Es gibt ihn nur für den HTTPS-Weg: Dort steckt der Schlüssel des
// Servers fest im Protokoll. Für HTTP/3 müsste der Link die Zertifikatsprüfung abschalten, und Apps wie Hiddify
// übergehen den Fingerabdruck, der sie ersetzt. Jeder im fremden Netz könnte sich dann als Server ausgeben.
func (p *Profile) AppLink() string {
	tcp := url.Values{
		"encryption": {"none"}, "flow": {"xtls-rprx-vision"}, "security": {"reality"}, "sni": {p.SNI},
		"fp": {"chrome"}, "pbk": {p.PublicKey}, "sid": {p.ShortID}, "type": {"tcp"},
	}
	vless := url.URL{
		Scheme: "vless", User: url.User(p.UUID), Host: net.JoinHostPort(p.Host, strconv.Itoa(int(p.TCPPort))),
		RawQuery: tcp.Encode(), Fragment: "HeimVPN",
	}
	return vless.String()
}

// Path ist der Ort, an dem der Client sein Profil ablegt.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "heimvpn", "profil.txt"), nil
}

func (p *Profile) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(p.Link()+"\n"), 0o600)
}

func Load(path string) (*Profile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(string(raw))
}
