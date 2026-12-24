package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sample() Profile {
	p := New("laptop")
	p.Host, p.TCPPort, p.UDPPort, p.SNI = "zuhause.example.org", 443, 443, "www.example.com"
	p.UUID, p.PublicKey, p.ShortID = "bf000d23-0752-40b4-affe-68f7707a9661", "pbk", "0123456789abcdef"
	p.Password, p.CertPin = "geheim", "cGlu"
	return p
}

func TestLinkRoundTrip(t *testing.T) {
	want := sample()
	got, err := Parse(want.Link())
	if err != nil {
		t.Fatal(err)
	}
	if *got != want {
		t.Fatalf("got %+v, want %+v", *got, want)
	}
}

func TestParseToleratesLineBreaks(t *testing.T) {
	p := sample()
	link := p.Link()
	if _, err := Parse("  " + link[:40] + "\r\n " + link[40:] + "\n"); err != nil {
		t.Fatal(err)
	}
}

func TestParseRejectsBadInput(t *testing.T) {
	p := sample()
	missing := sample()
	missing.CertPin = ""
	future := sample()
	future.Version = 99
	long, odd := sample(), sample()
	long.ShortID += "00"
	odd.ShortID = "xyz"
	for name, link := range map[string]string{
		"leer": "", "fremd": "vless://abc", "abgeschnitten": p.Link()[:50],
		"ohne Pin": missing.Link(), "neuere Version": future.Link(),
		"Kurz-ID zu lang": long.Link(), "Kurz-ID kein Hex": odd.Link(),
	} {
		if _, err := Parse(link); err == nil {
			t.Errorf("%s: Fehler erwartet", name)
		}
	}
}

func TestSaveLoad(t *testing.T) {
	p := sample()
	path := filepath.Join(t.TempDir(), "a", "profil.txt")
	if err := p.Save(path); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || *got != p {
		t.Fatalf("got %+v, err %v", got, err)
	}
}

func TestAppLink(t *testing.T) {
	p := sample()
	p.Host = "2001:db8::1"
	link := p.AppLink()
	if !strings.Contains(link, "@[2001:db8::1]:443") {
		t.Errorf("IPv6-Adresse nicht geklammert: %s", link)
	}
	if strings.Contains(link, "insecure") || !strings.Contains(link, "pbk="+p.PublicKey) {
		t.Errorf("Link prüft den Server nicht: %s", link)
	}
}

func TestSaveKeepsAccessPrivate(t *testing.T) {
	p := sample()
	path := filepath.Join(t.TempDir(), "a", "profil.txt")
	if err := p.Save(path); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: Rechte %v statt %v, %v", file, info.Mode().Perm(), want, err)
		}
	}
}

// Ein Link kommt per Chat oder QR-Code und kann alles Mögliche enthalten.
func FuzzParse(f *testing.F) {
	p := sample()
	f.Add(p.Link())
	f.Add("heimvpn://")
	f.Add("heimvpn://e30")
	f.Fuzz(func(t *testing.T, link string) {
		p, err := Parse(link)
		if err != nil {
			return
		}
		again, err := Parse(p.Link())
		if err != nil || *again != *p {
			t.Fatalf("gültiger Link überlebt das Speichern nicht: %v", err)
		}
	})
}
