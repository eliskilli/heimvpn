package client

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"heimvpn/internal/engine"
	"heimvpn/internal/profile"
	"heimvpn/internal/server"
)

// Echter Server und echter Client über den HTTP/3-Weg. Ein selbst gebauter Client kann jedes Ziel verlangen, deshalb
// muss der Server seine localhost-Dienste selbst schützen.
func TestServerAccess(t *testing.T) {
	free, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(free.Addr().(*net.TCPAddr).Port)
	free.Close()
	state, err := server.NewState("127.0.0.1", "www.tarnung.invalid", port, port)
	if err != nil {
		t.Fatal(err)
	}
	access := func(name string) *profile.Profile {
		if err := state.AddClient(name); err != nil {
			t.Fatal(err)
		}
		p, err := state.Profile(name)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	good, removed := access("laptop"), access("weg")
	if err := state.RemoveClient("weg"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- state.Run(ctx) }()
	defer cancel()

	tunnelFor := func(p *profile.Profile) *tunnel {
		tun, err := newTunnel(ctx, p, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tun.Close)
		return tun
	}
	reach := func(tun *tunnel) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_, err := tun.Ping(ctx, engine.PathHTTP3)
		return err
	}
	tun := tunnelFor(good)
	for deadline := time.Now().Add(10 * time.Second); ; {
		if err = reach(tun); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("Gegenprobe: gültiger Zugang geht nicht: %v", err)
		}
		select {
		case err := <-stopped:
			t.Fatalf("Server startet nicht: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
	}

	wrongPin, wrongPassword := *good, *good
	wrongPin.CertPin, wrongPassword.Password = "47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=", "falsch"
	for name, p := range map[string]*profile.Profile{"entferntes Gerät": removed, "falsches Kennwort": &wrongPassword, "fremder Server-Schlüssel": &wrongPin} {
		if reach(tunnelFor(p)) == nil {
			t.Errorf("%s: Verbindung steht", name)
		}
	}

	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "privat") }))
	defer private.Close()
	where, _ := url.Parse(private.URL)
	privatePort, _ := strconv.Atoi(where.Port())
	out, _ := tun.box.Outbound().Outbound(engine.PathHTTP3)
	for _, host := range []string{"127.0.0.1", "127.1.2.3", "0.0.0.0", "localhost", "::ffff:127.0.0.1", "::ffff:0:0", engine.Host} {
		web := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return out.DialContext(ctx, N.NetworkTCP, M.ParseSocksaddrHostPort(host, uint16(privatePort)))
			}}}
		if resp, err := web.Get(private.URL); err == nil {
			resp.Body.Close()
			t.Errorf("localhost-Dienst des Servers ist über %s erreichbar", host)
		}
	}
}
