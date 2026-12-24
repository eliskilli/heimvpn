package engine

import (
	"errors"
	"testing"
	"time"

	mDNS "github.com/miekg/dns"
)

func TestWithoutIPv6(t *testing.T) {
	query := new(mDNS.Msg).SetQuestion("zuhause.example.", mDNS.TypeAAAA)
	address, _ := mDNS.NewRR("zuhause.example. 60 IN AAAA 2001:db8::1")
	found, bare := new(mDNS.Msg).SetReply(query), new(mDNS.Msg).SetReply(query)
	found.Answer = []mDNS.RR{address}
	type reply struct {
		message *mDNS.Msg
		err     error
	}
	const patience = 20 * time.Millisecond
	for name, c := range map[string]struct {
		hasIPv4       bool
		after         time.Duration
		reply         reply
		addresses     int
		failed        bool
		atMost, least time.Duration
	}{
		"IPv6 vorhanden":                   {true, 0, reply{found, nil}, 1, false, patience, 0},
		"leere Antwort ohne Gültigkeit":    {true, 0, reply{bare, nil}, 0, false, patience, 0},
		"Router schweigt, IPv4 da":         {true, time.Second, reply{nil, errors.New("Zeit abgelaufen")}, 0, false, 10 * patience, patience},
		"nur IPv6, langsamer Namensserver": {false, 5 * patience, reply{found, nil}, 1, false, 20 * patience, 5 * patience},
		"gar keine Adresse":                {false, 0, reply{nil, errors.New("Fehler")}, 0, true, patience, 0},
	} {
		t.Run(name, func(t *testing.T) {
			got, start := make(chan reply, 2), time.Now()
			withoutIPv6(query, func() bool { return c.hasIPv4 }, patience, func(callback func(*mDNS.Msg, error)) {
				time.AfterFunc(c.after, func() { callback(c.reply.message, c.reply.err) })
			}, func(m *mDNS.Msg, err error) { got <- reply{m, err} })
			r := <-got
			if took := time.Since(start); took > c.atMost || took < c.least {
				t.Errorf("Dauer %v", took)
			}
			if (r.err != nil) != c.failed {
				t.Fatalf("Fehler: %v", r.err)
			}
			if c.failed {
				return
			}
			if len(r.message.Answer) != c.addresses || r.message.Id != query.Id {
				t.Errorf("Antwort: %v", r.message)
			}
			if c.addresses == 0 && len(r.message.Ns) != 1 {
				t.Error("sing-box kann sich die Antwort nicht merken")
			}
		})
	}
}
