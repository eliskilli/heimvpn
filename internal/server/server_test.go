package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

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
