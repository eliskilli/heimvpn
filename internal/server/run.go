package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"heimvpn/internal/engine"
)

// lanAddress ist die IPv4-Adresse, mit der dieser Rechner im Heimnetz spricht. Es wird kein Paket gesendet.
func lanAddress() (string, error) {
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return "", errors.New("keine Netzwerkverbindung gefunden")
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String(), nil
}

func (s *State) config(lan string, probePort int) engine.M {
	vlessUsers, hyUsers := []engine.M{}, []engine.M{}
	for _, c := range s.Clients {
		vlessUsers = append(vlessUsers, engine.M{"name": c.Name, "uuid": c.UUID, "flow": "xtls-rprx-vision"})
		hyUsers = append(hyUsers, engine.M{"name": c.Name, "password": c.Password})
	}
	self := []string{engine.Host + "/32"}
	return engine.M{
		"log": engine.M{"level": "warn", "timestamp": true},
		"dns": engine.M{"servers": []engine.M{{"type": "local", "tag": "heimnetz"}}},
		"inbounds": []engine.M{
			{
				"type": "vless", "tag": engine.PathHTTPS, "listen": "::", "listen_port": s.ListenPort, "users": vlessUsers,
				"tls": engine.M{
					"enabled": true, "server_name": s.SNI,
					"reality": engine.M{
						"enabled": true, "private_key": s.PrivateKey, "short_id": []string{s.ShortID},
						"handshake": engine.M{"server": s.SNI, "server_port": 443},
					},
				},
			},
			{
				"type": "hysteria2", "tag": engine.PathHTTP3, "listen": "::", "listen_port": s.ListenPort, "users": hyUsers,
				"tls": engine.M{
					"enabled": true, "server_name": s.SNI, "alpn": []string{"h3"},
					"certificate": []string{s.CertPEM}, "key": []string{s.KeyPEM},
				},
				// Wer ohne Zugang anklopft, bekommt die echte Webseite zu sehen.
				"masquerade": engine.M{"type": "proxy", "url": "https://" + s.SNI, "rewrite_host": true},
			},
		},
		"outbounds": []engine.M{{"type": "direct", "tag": "direct"}},
		"route": engine.M{
			"default_domain_resolver": "heimnetz",
			"final":                   "direct",
			"rules": []engine.M{
				{"action": "resolve", "strategy": "prefer_ipv4"},
				{"ip_cidr": self, "port": 53, "action": "hijack-dns"},
				{"ip_cidr": self, "port": engine.ProbePort, "network": "tcp", "action": "route", "outbound": "direct", "override_address": "127.0.0.1", "override_port": probePort},
				// Dienste, die nur auf localhost lauschen, sollen auch für VPN-Geräte unsichtbar bleiben. ::ffff:0:0/96 sind
				// IPv4-Adressen in IPv6-Schreibweise. UDP prüft zusätzlich localhostGuard.
				{"ip_cidr": []string{"0.0.0.0/8", "127.0.0.0/8", "::/128", "::1/128", "::ffff:0:0/96"}, "action": "reject"},
				{"ip_cidr": self, "action": "route", "outbound": "direct", "override_address": lan},
				{"ip_cidr": []string{"0.0.0.0/0", "::/0"}, "action": "route", "outbound": "direct"},
				// Übrig bleiben Adressen, auf die keine Regel passt, z. B. mit angehängtem Netzwerknamen (::1%lo).
				{"network": []string{"tcp", "udp"}, "action": "reject"},
			},
		},
	}
}

// probeHandler liefert Zufallsdaten für die Tempomessung. Zufall, damit nichts unterwegs komprimiert wird.
func probeHandler() http.Handler {
	block := make([]byte, 1<<20)
	rand.NewChaCha8([32]byte{}).Read(block)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, strings.Repeat("o", 1+rand.IntN(400)))
	})
	mux.HandleFunc("GET /down", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
		if err != nil || n < 1 || n > 1<<30 {
			http.Error(w, "bytes", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
		for n > 0 {
			chunk := block[:min(n, int64(len(block)))]
			if _, err := w.Write(chunk); err != nil {
				return
			}
			n -= int64(len(chunk))
		}
	})
	return mux
}

// Run betreibt den Server, bis ctx endet oder sich die LAN-Adresse ändert (dann startet systemd ihn neu).
func (s *State) Run(ctx context.Context) error {
	if len(s.Clients) == 0 {
		return errors.New("es ist noch kein Gerät eingerichtet, siehe: heimvpn server add NAME")
	}
	lan, err := lanAddress()
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	probe := &http.Server{Handler: probeHandler(), ReadHeaderTimeout: 10 * time.Second}
	go probe.Serve(listener)
	defer probe.Close()

	instance, err := engine.New(ctx, s.config(lan, listener.Addr().(*net.TCPAddr).Port))
	if err != nil {
		return err
	}
	defer instance.Close()
	instance.Router().AppendTracker(localhostGuard{})
	if err := instance.Start(); err != nil {
		return err
	}
	log.Printf("Server läuft auf Port %d (TCP und UDP), getarnt als %s, LAN-Adresse %s", s.ListenPort, s.SNI, lan)

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if now, err := lanAddress(); err == nil && now != lan {
				return fmt.Errorf("LAN-Adresse hat sich von %s zu %s geändert, Neustart nötig", lan, now)
			}
		}
	}
}

// CheckDisguise prüft, ob sich eine Webseite als Tarnung eignet: Sie muss TLS 1.3 und HTTP/2 sprechen.
func CheckDisguise(ctx context.Context, address, sni string, base *tls.Config) error {
	config := &tls.Config{}
	if base != nil {
		config = base.Clone()
	}
	config.ServerName, config.NextProtos, config.MinVersion = sni, []string{"h2", "http/1.1"}, tls.VersionTLS13
	conn, err := (&tls.Dialer{Config: config}).DialContext(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("%s ist nicht erreichbar oder kann kein TLS 1.3: %w", sni, err)
	}
	defer conn.Close()
	if conn.(*tls.Conn).ConnectionState().NegotiatedProtocol != "h2" {
		return fmt.Errorf("%s spricht kein HTTP/2 und fällt damit als Tarnung auf", sni)
	}
	return nil
}

// OffersHTTP3 meldet, ob die Webseite HTTP/3 ankündigt. Nur dann ist der HTTP/3-Weg eine passende Tarnung.
func OffersHTTP3(ctx context.Context, client *http.Client, url string) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()
	return strings.Contains(response.Header.Get("Alt-Svc"), "h3=")
}
