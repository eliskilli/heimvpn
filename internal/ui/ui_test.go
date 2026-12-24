package ui

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"heimvpn/internal/client"
	"heimvpn/internal/profile"
)

type fakeSession struct{ closed bool }

func (f *fakeSession) Status() client.Status {
	return client.Status{State: client.Connected, Active: "https"}
}
func (f *fakeSession) Remeasure()   {}
func (f *fakeSession) Close() error { f.closed = true; return nil }

func validLink() string {
	p := profile.New("laptop")
	p.Host, p.TCPPort, p.UDPPort, p.SNI, p.UUID, p.PublicKey = "a.example", 443, 443, "b.example", "u", "k"
	p.ShortID, p.Password, p.CertPin = "01", "p", "c"
	return p.Link()
}

func TestFlow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profil.txt")
	a, _ := New(path)
	locked := true // so, als wäre HeimVPN vorher abgestürzt
	a.locked, a.unlock, a.blocked = func() bool { return locked }, func() error { locked = false; return nil }, true
	running := &fakeSession{}
	a.connect = func(*profile.Profile) (session, error) { return running, nil }
	srv := httptest.NewServer(a.Handler("geheim"))
	defer srv.Close()
	post := func(name string, form url.Values) (status client.Status) {
		t.Helper()
		resp, err := http.PostForm(srv.URL+"/geheim/"+name, form)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	if s := post("disconnect", nil); s.State != client.Blocked {
		t.Errorf("alte Sperre wird nicht angezeigt: %q", s.State)
	}
	if s := post("unlock", nil); s.State != client.Disconnected || locked {
		t.Errorf("Sperre nicht aufgehoben: %q", s.State)
	}
	if s := post("connect", nil); s.Error == "" {
		t.Error("ohne Zugang darf Verbinden nicht gehen")
	}
	if s := post("profile", url.Values{"link": {"unsinn"}}); s.Error == "" {
		t.Error("falscher Link muss einen Fehler zeigen")
	}
	if s := post("profile", url.Values{"link": {validLink()}}); s.Error != "" {
		t.Fatal(s.Error)
	}
	if s := post("connect", nil); s.State != client.Connected {
		t.Errorf("Zustand %q", s.State)
	}
	if s := post("unlock", nil); s.Error == "" {
		t.Error("während der Verbindung darf niemand die Sperre aufheben")
	}
	if s := post("disconnect", nil); s.State != client.Disconnected || !running.closed {
		t.Errorf("nicht getrennt: %q", s.State)
	}
	if again, _ := New(path); again.profile == nil {
		t.Error("Zugang wurde nicht gespeichert")
	}
	a.connect = func(*profile.Profile) (session, error) { return nil, errors.New("Adapter fehlt") }
	if s := post("connect", nil); !strings.Contains(s.Error, "Adapter fehlt") {
		t.Errorf("Fehler wird verschluckt: %q", s.Error)
	}
}

func TestTokenIsRequired(t *testing.T) {
	a, _ := New(filepath.Join(t.TempDir(), "profil.txt"))
	srv := httptest.NewServer(a.Handler("geheim"))
	defer srv.Close()
	for _, path := range []string{"/", "/status", "/falsch/status"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: Status %d", path, resp.StatusCode)
		}
	}
}
