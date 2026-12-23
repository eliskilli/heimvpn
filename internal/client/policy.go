package client

import "time"

// Result ist das Messergebnis eines Wegs.
type Result struct {
	Path  string  `json:"path"`
	OK    bool    `json:"ok"`
	Ping  int64   `json:"ping"` // Millisekunden
	Mbit  float64 `json:"mbit"`
	Error string  `json:"error,omitempty"`
}

const (
	// Ein Wechsel trennt laufende Verbindungen. Er muss sich deshalb deutlich lohnen.
	switchGain = 1.3
	// Unter diesem Anteil des Startwerts gilt ein Weg als gedrosselt.
	throttledBelow = 0.4
)

// choose liefert den besten Weg. current bleibt, solange er funktioniert und kein anderer klar schneller ist.
func choose(current string, results []Result) string {
	var best, now *Result
	for i := range results {
		r := &results[i]
		if !r.OK {
			continue
		}
		if r.Path == current {
			now = r
		}
		if best == nil || r.Mbit > best.Mbit || r.Mbit == best.Mbit && r.Ping < best.Ping {
			best = r
		}
	}
	switch {
	case best == nil:
		return ""
	case now != nil && best.Mbit < now.Mbit*switchGain:
		return current
	default:
		return best.Path
	}
}

func throttled(baseline, now float64) bool { return baseline > 0 && now < baseline*throttledBelow }

// mbit rechnet Bytes in einer Zeitspanne in Megabit pro Sekunde um.
func mbit(bytes int64, elapsed time.Duration) float64 {
	if elapsed <= 0 {
		return 0
	}
	return float64(bytes) * 8 / 1e6 / elapsed.Seconds()
}
