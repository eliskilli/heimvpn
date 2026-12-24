package ui

import (
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"heimvpn/internal/profile"
)

func TestForeignPagesAreRejected(t *testing.T) {
	a, _ := New(filepath.Join(t.TempDir(), "profil.txt"))
	connected := false
	a.profile = &profile.Profile{}
	a.connect = func(*profile.Profile) (session, error) { connected = true; return &fakeSession{}, nil }
	address, stop, err := a.Serve()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	own, _ := url.Parse(address)
	for name, c := range map[string]struct {
		host, origin string
		status       int
	}{
		"fremder Name (DNS-Rebinding)": {"boese.example:" + own.Port(), "", 403},
		"localhost statt 127.0.0.1":    {"localhost:" + own.Port(), "", 403},
		"fremde Herkunft":              {own.Host, "https://boese.example", 403},
		"Herkunft null":                {own.Host, "null", 403},
		"anderer Port":                 {own.Host, "http://127.0.0.1:1", 403},
		"eigene Seite":                 {own.Host, "http://" + own.Host, 200},
	} {
		connected = false
		request, _ := http.NewRequest("POST", address+"connect", nil)
		request.Host = c.host
		if c.origin != "" {
			request.Header.Set("Origin", c.origin)
		}
		resp, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.status || connected != (c.status == 200) {
			t.Errorf("%s: Status %d, verbunden %v", name, resp.StatusCode, connected)
		}
		a.Close()
	}
}

func TestServeIsLocalAndUnguessable(t *testing.T) {
	a, _ := New(filepath.Join(t.TempDir(), "profil.txt"))
	first, stop, err := a.Serve()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	second, stop2, err := a.Serve()
	if err != nil {
		t.Fatal(err)
	}
	defer stop2()
	one, _ := url.Parse(first)
	two, _ := url.Parse(second)
	if len(strings.Trim(one.Path, "/")) < 26 || one.Path == two.Path {
		t.Errorf("Adresse ist zu erraten: %s, %s", one.Path, two.Path)
	}
	// 127.0.0.2 erreicht nur, wer auf allen Adressen lauscht.
	if conn, err := net.Dial("tcp4", "127.0.0.2:"+one.Port()); err == nil {
		conn.Close()
		t.Error("die Oberfläche lauscht nicht nur auf 127.0.0.1")
	}
}
