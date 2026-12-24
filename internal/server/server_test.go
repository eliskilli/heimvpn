package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"heimvpn/internal/engine"
)

func newState(t *testing.T) *State {
	t.Helper()
	s, err := NewState("zuhause.example.org", "www.example.com", 443, 8443)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddClient("laptop"); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStateSurvivesSaveAndKeepsSecretsPrivate(t *testing.T) {
	s := newState(t)
	path := filepath.Join(t.TempDir(), "etc", "server.json")
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadState(path)
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Profile("laptop")
	if err != nil {
		t.Fatal(err)
	}
	after, err := loaded.Profile("laptop")
	if err != nil || *before != *after {
		t.Fatalf("Profil hat sich geändert: %v", err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("Datei mit Schlüsseln hat Rechte %v", info.Mode().Perm())
	}
}

func TestProfileUsesPublicPort(t *testing.T) {
	p, err := newState(t).Profile("laptop")
	if err != nil {
		t.Fatal(err)
	}
	if p.TCPPort != 443 || p.UDPPort != 443 {
		t.Fatalf("Clients müssen den Router-Port nutzen, nicht den lokalen: %+v", p)
	}
}

func TestClientManagement(t *testing.T) {
	s := newState(t)
	if err := s.AddClient("laptop"); err == nil {
		t.Error("doppelter Name muss abgelehnt werden")
	}
	if err := s.AddClient("handy"); err != nil {
		t.Fatal(err)
	}
	if s.Clients[0].UUID == s.Clients[1].UUID || s.Clients[0].Password == s.Clients[1].Password {
		t.Error("jedes Gerät braucht eigene Zugangsdaten")
	}
	if err := s.RemoveClient("laptop"); err != nil || len(s.Clients) != 1 || s.Clients[0].Name != "handy" {
		t.Errorf("falsches Gerät entfernt: %+v, %v", s.Clients, err)
	}
	if err := s.RemoveClient("laptop"); err == nil {
		t.Error("unbekanntes Gerät muss einen Fehler geben")
	}
}

func TestNewStateRejectsURLs(t *testing.T) {
	for _, bad := range [][2]string{{"", "a.de"}, {"https://a.de", "a.de"}, {"a.de", "https://b.de"}, {"a.de", ""}} {
		if _, err := NewState(bad[0], bad[1], 443, 443); err == nil {
			t.Errorf("%v muss abgelehnt werden", bad)
		}
	}
}

func TestEngineAcceptsConfig(t *testing.T) {
	instance, err := engine.New(context.Background(), newState(t).config("192.168.178.20", 1234))
	if err != nil {
		t.Fatal(err)
	}
	instance.Close()
}

func TestProbeHandler(t *testing.T) {
	srv := httptest.NewServer(probeHandler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/down?bytes=2500000")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if n, _ := io.Copy(io.Discard, resp.Body); n != 2500000 {
		t.Fatalf("%d Bytes statt 2500000", n)
	}
	for _, bad := range []string{"0", "-5", "abc", "99999999999999"} {
		r, err := http.Get(srv.URL + "/down?bytes=" + bad)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Errorf("bytes=%s: Status %d", bad, r.StatusCode)
		}
	}
}

func TestCheckDisguise(t *testing.T) {
	start := func(h2 bool, max uint16) (string, *tls.Config) {
		srv := httptest.NewUnstartedServer(http.NotFoundHandler())
		srv.EnableHTTP2 = h2
		srv.TLS = &tls.Config{MaxVersion: max}
		srv.StartTLS()
		t.Cleanup(srv.Close)
		pool := x509.NewCertPool()
		pool.AddCert(srv.Certificate())
		return srv.Listener.Addr().String(), &tls.Config{RootCAs: pool}
	}
	for name, c := range map[string]struct {
		h2  bool
		max uint16
		ok  bool
	}{
		"geeignet": {true, tls.VersionTLS13, true}, "nur TLS 1.2": {true, tls.VersionTLS12, false}, "kein HTTP/2": {false, tls.VersionTLS13, false},
	} {
		address, config := start(c.h2, c.max)
		if err := CheckDisguise(context.Background(), address, "example.com", config); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOffersHTTP3(t *testing.T) {
	for header, want := range map[string]bool{`h3=":443"; ma=86400`: true, `h2=":443"`: false, "": false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Alt-Svc", header) }))
		if got := OffersHTTP3(t.Context(), srv.Client(), srv.URL); got != want {
			t.Errorf("%q: %v", header, got)
		}
		srv.Close()
	}
}

func TestWarnsAboutLocalAddress(t *testing.T) {
	for host, want := range map[string]bool{
		"192.168.178.20": true, "10.0.0.5": true, "100.64.3.4": true, "fe80::1": true, "fd00::1": true,
		"203.0.113.5": false, "100.128.0.1": false, "2001:db8::1": false, "zuhause.example.org": false,
	} {
		if onlyLocal(host) != want {
			t.Errorf("%s: %v", host, !want)
		}
	}
}

func TestHostWithoutPort(t *testing.T) {
	for host, ok := range map[string]bool{
		"zuhause.example.org": true, "203.0.113.5": true, "2001:db8::1": true,
		"zuhause.example.org:443": false, "203.0.113.5:443": false, "[2001:db8::1]": false,
	} {
		if _, err := NewState(host, "www.example.com", 443, 443); (err == nil) != ok {
			t.Errorf("%s: %v", host, err)
		}
	}
}

type packets []M.Socksaddr

func (p *packets) ReadPacket(buffer *buf.Buffer) (M.Socksaddr, error) {
	if len(*p) == 0 {
		return M.Socksaddr{}, io.EOF
	}
	next := (*p)[0]
	*p = (*p)[1:]
	buffer.WriteString(next.String())
	return next, nil
}

func TestLocalhostGuardChecksEveryPacket(t *testing.T) {
	name := M.ParseSocksaddrHostPort("spiel.example.org", 9)
	queue := packets{name}
	for _, address := range []string{"127.0.0.1", "8.8.8.8", "::ffff:127.0.0.1", "0.0.0.0", "::1", "::", "::1%lo", "192.168.1.5", "2001:db8::1"} {
		queue = append(queue, M.ParseSocksaddrHostPort(address, 9))
	}
	queue = append(queue, M.ParseSocksaddrHostPort("anderer.example.org", 9))
	conn := localhostGuard{}.RoutedPacketConnection(t.Context(), struct {
		N.PacketReader
		N.PacketWriter
		net.Conn
	}{PacketReader: &queue}, adapter.InboundContext{Destination: name}, nil, nil)

	var got []string
	for {
		buffer := buf.NewPacket()
		destination, err := conn.ReadPacket(buffer)
		if err != nil {
			break
		}
		if string(buffer.Bytes()) != destination.String() {
			t.Errorf("Paket an %s enthält Reste eines verworfenen: %s", destination, buffer.Bytes())
		}
		got = append(got, destination.String())
		buffer.Release()
	}
	want := []string{"spiel.example.org:9", "8.8.8.8:9", "192.168.1.5:9", "[2001:db8::1]:9"}
	if !slices.Equal(got, want) {
		t.Errorf("durchgelassen: %v, erwartet: %v", got, want)
	}
}

// Prüft die Regeln des Servers mit echten Verbindungen zu einem Dienst, der nur auf localhost lauscht.
func TestLocalhostServicesStayPrivate(t *testing.T) {
	private, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer private.Close()
	hits := make(chan struct{}, 10)
	go func() {
		for {
			conn, err := private.Accept()
			if err != nil {
				return
			}
			hits <- struct{}{}
			conn.Close()
		}
	}()
	port := private.Addr().(*net.TCPAddr).Port
	free, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	s := newState(t)
	s.ListenPort = uint16(free.Addr().(*net.TCPAddr).Port)
	free.Close()
	instance, err := engine.New(t.Context(), s.config("127.0.0.1", port))
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close()
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	reached := func(host string, port uint16) bool {
		ours, theirs := net.Pipe()
		defer ours.Close()
		done := make(chan struct{})
		go instance.Router().RouteConnectionEx(t.Context(), theirs, adapter.InboundContext{
			Inbound: engine.PathHTTPS, Destination: M.ParseSocksaddrHostPort(host, port),
		}, func(error) { close(done) })
		select {
		case <-hits:
			return true
		case <-done:
		case <-time.After(3 * time.Second):
		}
		select {
		case <-hits:
			return true
		case <-time.After(50 * time.Millisecond):
			return false
		}
	}
	if !reached(engine.Host, engine.ProbePort) {
		t.Fatal("Gegenprobe: der Messpunkt muss erreichbar sein")
	}
	for _, host := range []string{"127.0.0.1", "127.8.8.8", "0.0.0.0", "::ffff:127.0.0.1", "::1%lo", "localhost"} {
		if reached(host, uint16(port)) {
			t.Errorf("Dienst auf localhost ist über %s erreichbar", host)
		}
	}
}
