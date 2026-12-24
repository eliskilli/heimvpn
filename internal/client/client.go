// Package client baut den Tunnel auf, misst die Wege und hält die Verbindung.
package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/bufio"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"heimvpn/internal/engine"
	"heimvpn/internal/guard"
	"heimvpn/internal/profile"
)

var paths = []string{engine.PathHTTPS, engine.PathHTTP3}

const switchTag = "auto"

func config(p *profile.Profile, withAdapter bool) engine.M {
	c := engine.M{
		"log": engine.M{"level": "error", "timestamp": true},
		"dns": engine.M{
			"servers": []engine.M{
				// Namen löst der Server zuhause auf, damit das fremde Netz keine Anfragen sieht.
				{"type": "udp", "tag": "zuhause", "server": engine.Host, "detour": switchTag},
				// Nur für die Adresse des Servers selbst, bevor der Tunnel steht.
				bootstrapDNS(),
			},
			"final": "zuhause", "strategy": "ipv4_only",
		},
		"outbounds": []engine.M{
			{
				"type": "vless", "tag": engine.PathHTTPS, "server": p.Host, "server_port": p.TCPPort,
				"uuid": p.UUID, "flow": "xtls-rprx-vision",
				"tls": engine.M{
					"enabled": true, "server_name": p.SNI,
					"utls":    engine.M{"enabled": true, "fingerprint": "chrome"},
					"reality": engine.M{"enabled": true, "public_key": p.PublicKey, "short_id": p.ShortID},
				},
			},
			{
				"type": "hysteria2", "tag": engine.PathHTTP3, "server": p.Host, "server_port": p.UDPPort, "password": p.Password,
				"tls": engine.M{
					"enabled": true, "server_name": p.SNI, "alpn": []string{"h3"},
					"certificate_public_key_sha256": []string{p.CertPin},
				},
			},
			{"type": "selector", "tag": switchTag, "outbounds": paths, "interrupt_exist_connections": true},
		},
		"route": engine.M{
			"final": switchTag, "auto_detect_interface": withAdapter,
			"default_domain_resolver": engine.M{"server": "vor-ort", "strategy": "prefer_ipv4"},
			"rules": []engine.M{
				{"port": 53, "action": "hijack-dns"},
				// IPv6 wird abgefangen und abgelehnt, sonst liefe es am Tunnel vorbei.
				{"ip_version": 6, "action": "reject"},
				// Browser weichen von HTTP/3 auf HTTP/2 aus. Doppeltes QUIC wäre langsamer.
				{"network": "udp", "port": 443, "action": "reject"},
			},
		},
	}
	if withAdapter {
		addresses := []string{"10.255.78.1/30"}
		if hasIPv6() {
			addresses = append(addresses, "fd68:6569:6d76::1/126")
		}
		c["inbounds"] = []engine.M{{
			"type": "tun", "tag": "adapter", "interface_name": guard.Adapter,
			"address":    addresses,
			"auto_route": true, "strict_route": true,
		}}
	}
	if withAdapter && runtime.GOOS == "linux" {
		// Daran erkennt die Notsperre die Verbindungen von HeimVPN selbst.
		c["route"].(engine.M)["default_mark"] = guard.Mark
	}
	return c
}

// bootstrapDNS löst die Adresse des Servers auf. Mit systemd-resolved fragt HeimVPN dessen Quelle direkt, denn
// Anfragen von systemd-resolved am Tunnel vorbei hält die Notsperre auf.
func bootstrapDNS() engine.M {
	if runtime.GOOS == "linux" && strings.Contains(readFile("/etc/resolv.conf"), "127.0.0.53") {
		for line := range strings.Lines(readFile("/run/systemd/resolve/resolv.conf")) {
			if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "nameserver" {
				return engine.M{"type": "udp", "tag": "vor-ort", "server": fields[1]}
			}
		}
	}
	return engine.M{"type": "local", "tag": "vor-ort", "prefer_go": true}
}

func readFile(path string) string {
	raw, _ := os.ReadFile(path)
	return string(raw)
}

// hasIPv6 meldet, ob das System IPv6 kennt. Ist es abgeschaltet, lehnt es auch die Adresse des Adapters ab.
func hasIPv6() bool {
	conn, err := net.ListenPacket("udp6", "[::1]:0")
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// tunnel ist das echte Netz hinter dem Monitor.
type tunnel struct {
	box            *box.Box
	selector       *group.Selector
	outbounds      map[string]adapter.Outbound
	clients        map[string]*http.Client
	received, sent atomic.Int64
}

var _ adapter.ConnectionTracker = (*tunnel)(nil)

func newTunnel(ctx context.Context, p *profile.Profile, withAdapter bool) (*tunnel, error) {
	instance, err := engine.New(ctx, config(p, withAdapter))
	if err != nil {
		return nil, err
	}
	t := &tunnel{box: instance, outbounds: map[string]adapter.Outbound{}, clients: map[string]*http.Client{}}
	instance.Router().AppendTracker(t)
	if err := instance.Start(); err != nil {
		instance.Close()
		return nil, err
	}
	out, _ := instance.Outbound().Outbound(switchTag)
	t.selector = out.(*group.Selector)
	for _, path := range paths {
		out, _ := instance.Outbound().Outbound(path)
		t.outbounds[path] = out
		t.clients[path] = &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return out.DialContext(ctx, N.NetworkTCP, M.ParseSocksaddrHostPort(engine.Host, engine.ProbePort))
			},
		}}
	}
	return t, nil
}

func (t *tunnel) Close() {
	for _, c := range t.clients {
		c.CloseIdleConnections()
	}
	t.box.Close()
}

func (t *tunnel) get(ctx context.Context, path, target string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+engine.Host+target, nil)
	if err != nil {
		return nil, err
	}
	response, err := t.clients[path].Do(request)
	if err != nil {
		return nil, explain(path, err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("unerwartete Antwort vom Server: %s", response.Status)
	}
	return response, nil
}

func (t *tunnel) Ping(ctx context.Context, path string) (time.Duration, error) {
	start := time.Now()
	// Anfrage und Antwort sind jedes Mal anders lang, damit im fremden Netz kein festes Muster entsteht.
	response, err := t.get(ctx, path, "/ping?"+strings.Repeat("x", rand.IntN(400)))
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	_, err = io.Copy(io.Discard, response.Body)
	return time.Since(start), err
}

const streams = 4

func (t *tunnel) Download(ctx context.Context, path string, limit int64, duration time.Duration) (float64, error) {
	// Der Aufbau zählt nicht zur Messzeit, bekommt aber eine eigene Grenze.
	ctx, cancel := context.WithTimeout(ctx, duration+defaultTiming.pingTimeout)
	defer cancel()
	var (
		total   atomic.Int64
		first   atomic.Int64 // Zeitpunkt des ersten Bytes
		wg      sync.WaitGroup
		once    sync.Once
		lastErr atomic.Value
	)
	for range streams {
		wg.Go(func() {
			response, err := t.get(ctx, path, "/down?bytes="+strconv.FormatInt(limit/streams, 10))
			if err != nil {
				lastErr.Store(err)
				return
			}
			defer response.Body.Close()
			once.Do(func() {
				first.Store(time.Now().UnixNano())
				time.AfterFunc(duration, cancel)
			})
			buffer := make([]byte, 64<<10)
			for {
				n, err := response.Body.Read(buffer)
				total.Add(int64(n))
				if err != nil {
					return
				}
			}
		})
	}
	wg.Wait()
	if total.Load() == 0 {
		if err, ok := lastErr.Load().(error); ok {
			return 0, err
		}
		return 0, errors.New("Verbindung steht, aber es kommen keine Daten an")
	}
	return mbit(total.Load(), time.Since(time.Unix(0, first.Load()))), nil
}

func (t *tunnel) Select(path string) { t.selector.SelectOutbound(path) }

func (t *tunnel) Keep(paths ...string) {
	for path, client := range t.clients {
		keep := slices.Contains(paths, path)
		if !keep {
			client.CloseIdleConnections()
		}
		if keeper, ok := t.outbounds[path].(adapter.IdleConnectionKeeper); ok {
			keeper.SetKeepIdleConnections(keep)
		}
	}
}

func (t *tunnel) Received() int64 { return t.received.Load() }

func (t *tunnel) RoutedConnection(_ context.Context, conn net.Conn, _ adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) net.Conn {
	return bufio.NewInt64CounterConn(conn, []*atomic.Int64{&t.sent}, []*atomic.Int64{&t.received})
}

func (t *tunnel) RoutedPacketConnection(_ context.Context, conn N.PacketConn, _ adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) N.PacketConn {
	return bufio.NewInt64CounterPacketConn(conn, []*atomic.Int64{&t.sent}, nil, []*atomic.Int64{&t.received}, nil)
}

func (t *tunnel) RoutedFlow(context.Context, adapter.InboundContext, adapter.Rule, adapter.Outbound) tun.FlowTracker {
	return nil
}

// explain übersetzt technische Fehler in das, was man dagegen tun kann.
func explain(path string, err error) error {
	port := "TCP"
	if path == engine.PathHTTP3 {
		port = "UDP"
	}
	log.Printf("Weg %s: %v", path, err)
	is := func(codes ...syscall.Errno) bool {
		return slices.ContainsFunc(codes, func(code syscall.Errno) bool { return errors.Is(err, code) })
	}
	says := func(text string) bool { return strings.Contains(err.Error(), text) } // wo sing-box keinen Fehlertyp liefert
	switch {
	case says("lookup "):
		return errors.New("die Server-Adresse lässt sich nicht auflösen. Ist der DynDNS-Name richtig und das Internet erreichbar?")
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("keine Antwort. Das Netz sperrt diesen Weg oder die %s-Portfreigabe am Router fehlt", port)
	case is(syscall.ECONNREFUSED, 10061): // Windows hat eigene Nummern
		return fmt.Errorf("Verbindung abgelehnt. Läuft der Server, und zeigt die %s-Portfreigabe auf ihn?", port)
	case is(syscall.ENETUNREACH, syscall.EHOSTUNREACH, 10051, 10065):
		return errors.New("dieses Gerät hat gerade kein Internet. Prüfe WLAN oder Kabel")
	case says("reality verification failed"), says("unrecognized remote public key"):
		return errors.New("der Schlüssel des Servers passt nicht zu deinem Zugang. Hast du den Server neu eingerichtet? Dann hol dir dort einen neuen Link")
	case errors.Is(err, io.EOF), says("authentication failed"):
		return errors.New("der Server lehnt dieses Gerät ab. Vielleicht wurde es dort entfernt. Neuer Zugang: sudo heimvpn server add NAME")
	}
	return fmt.Errorf("unerwarteter Fehler. Einzelheiten: %w", err)
}

// Status ist das, was die Oberfläche anzeigt.
type Status struct {
	State    State    `json:"state"`
	Active   string   `json:"active"`
	Results  []Result `json:"results"`
	Received int64    `json:"received"`
	Sent     int64    `json:"sent"`
	Since    int64    `json:"since"` // Unix-Millisekunden
	Error    string   `json:"error,omitempty"`
}

// Session ist eine laufende Verbindung.
type Session struct {
	tunnel  *tunnel
	monitor *monitor
	since   time.Time
	cancel  context.CancelFunc
	done    chan struct{}
}

// Connect schaltet zuerst die Notsperre ein, damit schon beim Aufbau nichts ungeschützt hinausgeht.
func Connect(p *profile.Profile) (*Session, error) {
	leftover := guard.Locked()
	if err := guard.Lock(); err != nil {
		return nil, fmt.Errorf("die Notsperre ließ sich nicht einschalten: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t, err := newTunnel(ctx, p, true)
	if err == nil {
		// Jetzt gibt es den Adapter, und die Sperre kann ihn freigeben.
		if err = guard.Lock(); err != nil {
			t.Close()
		}
	}
	if err != nil {
		cancel()
		if !leftover { // Eine Sperre aus einem früheren Absturz hebt nur der Nutzer auf.
			err = errors.Join(err, guard.Unlock())
		}
		return nil, err
	}
	s := &Session{tunnel: t, monitor: newMonitor(t, paths, defaultTiming), since: time.Now(), cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		s.monitor.run(ctx)
	}()
	return s, nil
}

// Close trennt und hebt die Notsperre auf.
func (s *Session) Close() error {
	s.cancel()
	<-s.done
	s.tunnel.Close()
	if err := guard.Unlock(); err != nil {
		return fmt.Errorf("die Notsperre ließ sich nicht aufheben, „Neu starten“ löst sie: %w", err)
	}
	return nil
}

func (s *Session) Remeasure() {
	select {
	case s.monitor.remind <- struct{}{}:
	default: // läuft schon
	}
}

func (s *Session) Status() Status {
	state, active, results := s.monitor.snapshot()
	return Status{
		State: state, Active: active, Results: results,
		Received: s.tunnel.received.Load(), Sent: s.tunnel.sent.Load(), Since: s.since.UnixMilli(),
	}
}

// Test misst alle Wege, ohne das System umzustellen. Dafür sind keine Administratorrechte nötig.
func Test(ctx context.Context, p *profile.Profile) ([]Result, error) {
	t, err := newTunnel(ctx, p, false)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	m := newMonitor(t, paths, defaultTiming)
	m.measure(ctx, "")
	_, _, results := m.snapshot()
	return results, ctx.Err()
}
