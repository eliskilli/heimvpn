package client

import (
	"context"
	"log"
	"math/rand/v2"
	"slices"
	"sync"
	"time"
)

// network ist die Verbindung zur Außenwelt. In Tests wird sie ersetzt.
type network interface {
	Ping(ctx context.Context, path string) (time.Duration, error)
	// Download lädt höchstens limit Bytes und höchstens so lange wie duration.
	Download(ctx context.Context, path string, limit int64, duration time.Duration) (float64, error)
	Select(path string)
	// Keep hält nur die Verbindungen dieser Wege offen, wenn gerade nichts läuft.
	Keep(paths ...string)
	// Fresh lässt den nächsten Ping eine neue Verbindung aufbauen, wie es auch die Programme des Nutzers tun.
	Fresh(path string)
	// Reset trennt alles, was noch an einem toten Weg hängt, auch die Verbindungen der Programme.
	Reset(ctx context.Context)
	Received() int64 // bisher vom Nutzer empfangene Bytes
}

type timing struct {
	ping, pingTimeout time.Duration
	pingAgain         time.Duration // Abstand nach einem Fehlschlag
	retry             time.Duration
	check, recheck    time.Duration
	fresh             time.Duration // so oft prüft ein Ping auch den Aufbau einer neuen Verbindung
	revive            time.Duration // so lange nach der Messung wird ein ausgefallener Weg wieder probiert
	full, small       time.Duration
	fullBytes         int64
	smallBytes        int64
	failures          int
}

var defaultTiming = timing{
	ping: 5 * time.Second, pingTimeout: 4 * time.Second, pingAgain: time.Second, retry: 3 * time.Second,
	check: 10 * time.Minute, recheck: 30 * time.Second, fresh: 30 * time.Second, revive: time.Minute,
	full: 3 * time.Second, small: 2 * time.Second,
	fullBytes: 25 << 20, smallBytes: 4 << 20,
	failures: 2,
}

type State string

const (
	Disconnected State = "getrennt"
	Measuring    State = "misst"
	Connected    State = "verbunden"
	Reconnecting State = "sucht"
	Blocked      State = "gesperrt" // Notsperre aus einem früheren Absturz ist noch aktiv
)

type monitor struct {
	net    network
	paths  []string
	t      timing
	remind chan struct{} // Nutzer hat „Neu messen“ gedrückt

	mu       sync.Mutex
	state    State
	active   string
	results  []Result
	baseline float64
}

func newMonitor(net network, paths []string, t timing) *monitor {
	return &monitor{net: net, paths: paths, t: t, state: Measuring, remind: make(chan struct{}, 1)}
}

func (m *monitor) set(change func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change()
}

func (m *monitor) snapshot() (State, string, []Result) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, m.active, append([]Result(nil), m.results...)
}

func (m *monitor) use(path string) {
	m.net.Select(path)
	m.set(func() { m.active, m.state = path, Measuring })
}

// measure prüft alle Wege und stellt den besten ein. false heißt: kein Weg funktioniert.
func (m *monitor) measure(ctx context.Context, current string) bool {
	m.net.Keep(m.paths...)
	results := make([]Result, len(m.paths))
	type answer struct {
		index int
		ping  time.Duration
		err   error
	}
	answers := make(chan answer, len(m.paths))
	for i, path := range m.paths {
		go func() {
			ctx, cancel := context.WithTimeout(ctx, m.t.pingTimeout)
			defer cancel()
			ping, err := m.net.Ping(ctx, path)
			answers <- answer{i, ping, err}
		}()
	}
	for range m.paths {
		a := <-answers
		r := Result{Path: m.paths[a.index], OK: a.err == nil, Ping: a.ping.Milliseconds()}
		if a.err != nil {
			r.Error = a.err.Error()
		} else if current == "" {
			// Sofort den ersten funktionierenden Weg nutzen, gemessen wird nebenher.
			current = r.Path
			m.use(current)
		}
		results[a.index] = r
	}
	// Nacheinander, sonst nehmen sich die Wege gegenseitig die Bandbreite weg.
	for i := range results {
		if !results[i].OK {
			continue
		}
		speed, err := m.net.Download(ctx, results[i].Path, m.t.fullBytes, m.t.full)
		results[i].Mbit = speed
		if err != nil {
			results[i].OK, results[i].Error = false, err.Error()
		}
	}
	if ctx.Err() != nil {
		return false
	}
	m.set(func() { m.results = results })
	for _, r := range results {
		log.Printf("Messung %s: ok=%v ping=%dms tempo=%.1f Mbit/s %s", r.Path, r.OK, r.Ping, r.Mbit, r.Error)
	}
	best := choose(current, results)
	if best == "" {
		return false
	}
	m.use(best)
	m.net.Keep(best) // sonst sendet der ungenutzte Weg stundenlang regelmäßige Lebenszeichen
	speed, err := m.capacity(ctx, best)
	if err != nil { // mit einem Startwert nahe 0 fiele eine Drosselung nie auf
		speed = results[slices.Index(m.paths, best)].Mbit
	}
	m.set(func() { m.baseline, m.state = speed, Connected })
	log.Printf("Aktiver Weg: %s", best)
	return true
}

// capacity ist das Tempo einer kleinen Messung plus das, was der Nutzer währenddessen selbst geladen hat.
func (m *monitor) capacity(ctx context.Context, path string) (float64, error) {
	before, start := m.net.Received(), time.Now()
	speed, err := m.net.Download(ctx, path, m.t.smallBytes, m.t.small)
	return speed + mbit(m.net.Received()-before, time.Since(start)), err
}

// run hält die Verbindung am Leben, bis ctx endet.
func (m *monitor) run(ctx context.Context) {
	failures, slow := 0, 0
	var nextCheck, nextFresh, nextRevive time.Time
	revive := m.t.revive
	// remeasure wählt neu und wiederholt das, bis wieder ein Weg geht.
	remeasure := func(state State, current string) {
		m.set(func() {
			m.state, m.active = state, current
			if state == Reconnecting {
				m.results = nil // die alten Werte gelten nicht mehr
			}
		})
		for !m.measure(ctx, current) {
			m.set(func() { m.state, m.active = Reconnecting, "" })
			current = ""
			if !sleep(ctx, m.t.retry) {
				return
			}
		}
		now := time.Now()
		failures, slow, nextCheck, nextFresh, nextRevive = 0, 0, now.Add(m.t.check), now.Add(m.t.fresh), now.Add(revive)
	}

	remeasure(Measuring, "")
	for {
		wait := m.t.ping*3/5 + rand.N(m.t.ping*2/5) // unregelmäßig, denn ein fester Takt fällt auf
		if failures > 0 {
			wait = m.t.pingAgain
		}
		select {
		case <-ctx.Done():
			return
		case <-m.remind:
			_, active, _ := m.snapshot()
			remeasure(Measuring, active)
			continue
		case <-time.After(wait):
		}
		_, active, _ := m.snapshot()
		if time.Now().After(nextFresh) {
			m.net.Fresh(active)
			nextFresh = time.Now().Add(m.t.fresh*2/3 + rand.N(m.t.fresh*2/3))
		}
		err := m.ping(ctx, active)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			failures++
			log.Printf("Weg %s antwortet nicht (%d/%d): %v", active, failures, m.t.failures, err)
			if failures >= m.t.failures {
				m.net.Reset(ctx)
				revive = m.t.revive
				remeasure(Reconnecting, "")
			}
			continue
		}
		failures = 0
		if time.Now().After(nextRevive) {
			// Der ausgefallene Weg kann der schnellere sein. Der Abstand wächst, falls er doch nichts taugt.
			revive = min(2*revive, m.t.check)
			nextRevive = time.Now().Add(revive)
			if m.revived(ctx) {
				log.Print("Ein ausgefallener Weg antwortet wieder")
				remeasure(Measuring, active)
				continue
			}
			m.net.Keep(active)
		}
		if time.Now().Before(nextCheck) {
			continue
		}
		speed, err := m.capacity(ctx, active)
		if err == nil && !throttled(m.baseline, speed) {
			slow, nextCheck = 0, time.Now().Add(m.t.check)
			continue
		}
		slow++
		nextCheck = time.Now().Add(m.t.recheck)
		if slow >= 2 {
			log.Printf("Weg %s ist eingebrochen: %.1f statt %.1f Mbit/s", active, speed, m.baseline)
			remeasure(Measuring, active)
		}
	}
}

func (m *monitor) ping(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, m.t.pingTimeout)
	defer cancel()
	_, err := m.net.Ping(ctx, path)
	return err
}

// revived meldet, ob ein bei der letzten Messung ausgefallener Weg wieder antwortet.
func (m *monitor) revived(ctx context.Context) bool {
	_, _, results := m.snapshot()
	return slices.ContainsFunc(results, func(r Result) bool { return !r.OK && m.ping(ctx, r.Path) == nil })
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
