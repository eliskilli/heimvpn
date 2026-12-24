package client

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestChoose(t *testing.T) {
	ok := func(path string, speed float64) Result { return Result{Path: path, OK: true, Mbit: speed} }
	dead := func(path string) Result { return Result{Path: path} }
	for name, c := range map[string]struct {
		current string
		results []Result
		want    string
	}{
		"schnellster gewinnt":            {"", []Result{ok("a", 10), ok("b", 50)}, "b"},
		"guter Ping schlägt Tempo nicht": {"", []Result{{Path: "a", OK: true, Ping: 5, Mbit: 1}, {Path: "b", OK: true, Ping: 80, Mbit: 40}}, "b"},
		"kleiner Vorteil reicht nicht":   {"a", []Result{ok("a", 40), ok("b", 50)}, "a"},
		"großer Vorteil reicht":          {"a", []Result{ok("a", 10), ok("b", 50)}, "b"},
		"toter Weg wird verlassen":       {"a", []Result{dead("a"), ok("b", 1)}, "b"},
		"nichts geht":                    {"a", []Result{dead("a"), dead("b")}, ""},
	} {
		if got := choose(c.current, c.results); got != c.want {
			t.Errorf("%s: %q statt %q", name, got, c.want)
		}
	}
}

// fakeNet ist ein Netz, dessen Tempo je Weg der Test bestimmt. 0 heißt gesperrt.
type fakeNet struct {
	mu       sync.Mutex
	speed    map[string]float64
	user     float64 // Nutzerverkehr während einer Messung in Mbit/s
	received int64
	selected string
	switches int
	kept     []string
	stale    bool // neue Verbindungen scheitern, bestehende gehen weiter
	fresh    bool // der nächste Ping baut eine neue Verbindung auf
	noSmall  bool // die nächste kleine Messung scheitert
	resets   int
}

func (f *fakeNet) Fresh(string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fresh = true
}

func (f *fakeNet) Reset(context.Context) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resets++
}

func (f *fakeNet) Keep(paths ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kept = paths
}

func (f *fakeNet) set(path string, speed float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.speed[path] = speed
}

func (f *fakeNet) Ping(_ context.Context, path string) (time.Duration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.speed[path] == 0 || f.stale && f.fresh && path == "http3" {
		return 0, errors.New("gesperrt")
	}
	return time.Millisecond, nil
}

func (f *fakeNet) Download(_ context.Context, path string, limit int64, _ time.Duration) (float64, error) {
	time.Sleep(2 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.speed[path] == 0 {
		return 0, errors.New("gesperrt")
	}
	if limit == 1 && f.noSmall {
		f.noSmall = false
		return 0, errors.New("abgebrochen")
	}
	f.received += int64(f.user * 1e6 / 8 * 0.002)
	return f.speed[path] - f.user, nil
}

func (f *fakeNet) Select(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.selected != path {
		f.switches++
	}
	f.selected = path
}

func (f *fakeNet) Received() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.received
}

func startMonitor(t *testing.T, speed map[string]float64) (*fakeNet, *monitor) {
	t.Helper()
	return start(t, &fakeNet{speed: speed})
}

func start(t *testing.T, net *fakeNet) (*fakeNet, *monitor) {
	t.Helper()
	ms := time.Millisecond
	m := newMonitor(net, []string{"https", "http3"}, timing{
		ping: 2 * ms, pingTimeout: 50 * ms, pingAgain: ms, retry: 2 * ms, check: 20 * ms, recheck: 4 * ms, full: ms, small: ms, failures: 3,
		fresh: 10 * ms, revive: 10 * ms, fullBytes: 2, smallBytes: 1,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return net, m
}

func waitFor(t *testing.T, m *monitor, state State, active string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s, a, _ := m.snapshot(); s == state && a == active {
			return
		}
		time.Sleep(time.Millisecond)
	}
	s, a, _ := m.snapshot()
	t.Fatalf("Zustand %q über %q, erwartet %q über %q", s, a, state, active)
}

func TestPicksFasterPath(t *testing.T) {
	_, m := startMonitor(t, map[string]float64{"https": 90, "http3": 2})
	waitFor(t, m, Connected, "https")
}

func TestKeepsOnlyTheUsedPathOpen(t *testing.T) {
	net, m := startMonitor(t, map[string]float64{"https": 50, "http3": 90})
	waitFor(t, m, Connected, "http3")
	net.mu.Lock()
	defer net.mu.Unlock()
	if !slices.Equal(net.kept, []string{"http3"}) {
		t.Errorf("offen bleiben %v", net.kept)
	}
}

func TestSwitchesWhenPathDies(t *testing.T) {
	net, m := startMonitor(t, map[string]float64{"https": 50, "http3": 90})
	waitFor(t, m, Connected, "http3")
	net.set("http3", 0)
	waitFor(t, m, Connected, "https")
}

func TestSwitchesWhenPathGetsThrottled(t *testing.T) {
	net, m := startMonitor(t, map[string]float64{"https": 50, "http3": 90})
	waitFor(t, m, Connected, "http3")
	net.set("http3", 3)
	waitFor(t, m, Connected, "https")
}

func TestRecoversAfterTotalOutage(t *testing.T) {
	net, m := startMonitor(t, map[string]float64{"https": 50, "http3": 0})
	waitFor(t, m, Connected, "https")
	net.set("https", 0)
	waitFor(t, m, Reconnecting, "")
	net.set("http3", 20)
	waitFor(t, m, Connected, "http3")
}

func TestOwnDownloadIsNotMistakenForThrottling(t *testing.T) {
	net, m := startMonitor(t, map[string]float64{"https": 50, "http3": 90})
	waitFor(t, m, Connected, "http3")
	time.Sleep(10 * time.Millisecond)
	net.mu.Lock()
	net.user, net.switches = 75, 0 // Nutzer lädt selbst, für die Messung bleibt wenig übrig
	net.mu.Unlock()
	time.Sleep(150 * time.Millisecond)
	if net.mu.Lock(); net.switches != 0 {
		t.Errorf("%d unnötige Wechsel", net.switches)
	}
	net.mu.Unlock()
}

func TestNoticesWhenOnlyNewConnectionsFail(t *testing.T) {
	net, m := startMonitor(t, map[string]float64{"https": 50, "http3": 90})
	waitFor(t, m, Connected, "http3")
	net.mu.Lock()
	net.stale = true
	net.mu.Unlock()
	waitFor(t, m, Connected, "https")
	if net.mu.Lock(); net.resets == 0 {
		t.Error("tote Verbindungen bleiben offen")
	}
	net.mu.Unlock()
}

func TestReturnsToFasterPathAfterOutage(t *testing.T) {
	net, m := startMonitor(t, map[string]float64{"https": 3, "http3": 0})
	waitFor(t, m, Connected, "https")
	net.set("http3", 90)
	waitFor(t, m, Connected, "http3")
}

func TestThrottlingIsNoticedAfterFailedBaseline(t *testing.T) {
	net, m := start(t, &fakeNet{speed: map[string]float64{"https": 50, "http3": 90}, noSmall: true})
	waitFor(t, m, Connected, "http3")
	net.set("http3", 3)
	waitFor(t, m, Connected, "https")
}
