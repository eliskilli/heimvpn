package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"

	"heimvpn/internal/engine"
	"heimvpn/internal/profile"
)

func TestEngineAcceptsConfig(t *testing.T) {
	p := profile.New("laptop")
	p.Host, p.TCPPort, p.UDPPort, p.SNI = "zuhause.example", 443, 443, "www.example.com"
	p.UUID, p.Password, p.ShortID = "bf000d23-0752-40b4-affe-68f7707a9661", "geheim", "0123456789abcdef"
	p.PublicKey, p.CertPin = "jNXHt1yRo0vDuchQlIP6Z0ZvjT3KtzVI-T4E7RoLJS0", "47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="
	for _, withAdapter := range []bool{true, false} {
		instance, err := engine.New(context.Background(), config(&p, withAdapter))
		if err != nil {
			t.Fatal(err)
		}
		instance.Close()
	}
}

func TestExplain(t *testing.T) {
	for want, err := range map[string]error{
		"nicht auflösen":   errors.New("lookup zuhause.example: NXDOMAIN"),
		"UDP-Portfreigabe": fmt.Errorf("get: %w", context.DeadlineExceeded),
		"abgelehnt":        fmt.Errorf("dial: %w", syscall.ECONNREFUSED),
	} {
		if got := explain(engine.PathHTTP3, err).Error(); !strings.Contains(got, want) {
			t.Errorf("%v: %q enthält nicht %q", err, got, want)
		}
	}
}
