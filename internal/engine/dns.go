package engine

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	mDNS "github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
)

const (
	ipv6Patience = 300 * time.Millisecond
	ipv6Pause    = 30 // Sekunden, bis wieder nach IPv6 gefragt wird
)

// localDNS fragt den Namensserver des Netzes, in dem das Gerät gerade ist. sing-box fragt immer nach IPv4 und IPv6 und
// wartet auf beides. Manche Router beantworten Fragen nach IPv6 nie oder so, dass sing-box sich die Antwort nicht merkt.
// Dann hinge jede neue Verbindung. Hat der Server eine IPv4-Adresse, gilt eine fehlende Antwort deshalb als „kein IPv6“.
type localDNS struct {
	*local.Transport
	hasIPv4 atomic.Bool
}

func registerLocalDNS(registry *dns.TransportRegistry) {
	dns.RegisterTransport(registry, C.DNSTypeLocal, func(ctx context.Context, logger log.ContextLogger, tag string, options option.LocalDNSServerOptions) (adapter.DNSTransport, error) {
		inner, err := local.NewTransport(ctx, logger, tag, options)
		if err != nil {
			return nil, err
		}
		return &localDNS{Transport: inner.(*local.Transport)}, nil
	})
}

func (l *localDNS) ExchangeAsync(ctx context.Context, query *mDNS.Msg, callback func(*mDNS.Msg, error)) {
	if query.Question[0].Qtype != mDNS.TypeAAAA {
		l.Transport.ExchangeAsync(ctx, query, func(response *mDNS.Msg, err error) {
			if err == nil && query.Question[0].Qtype == mDNS.TypeA {
				l.hasIPv4.Store(len(response.Answer) > 0)
			}
			callback(response, err)
		})
		return
	}
	withoutIPv6(query, l.hasIPv4.Load, ipv6Patience, func(callback func(*mDNS.Msg, error)) {
		l.Transport.ExchangeAsync(ctx, query.Copy(), callback)
	}, callback)
}

func (l *localDNS) Exchange(ctx context.Context, query *mDNS.Msg) (response *mDNS.Msg, err error) {
	done := make(chan struct{})
	l.ExchangeAsync(ctx, query, func(r *mDNS.Msg, e error) {
		response, err = r, e
		close(done)
	})
	<-done
	return
}

// withoutIPv6 reicht die Antwort auf eine Frage nach IPv6 weiter oder ersetzt sie durch „gibt es nicht“.
func withoutIPv6(query *mDNS.Msg, hasIPv4 func() bool, patience time.Duration, ask func(func(*mDNS.Msg, error)), callback func(*mDNS.Msg, error)) {
	none := new(mDNS.Msg).SetReply(query)
	none.RecursionAvailable = true
	none.Ns = []mDNS.RR{&mDNS.SOA{
		Hdr: mDNS.RR_Header{Name: query.Question[0].Name, Rrtype: mDNS.TypeSOA, Class: mDNS.ClassINET, Ttl: ipv6Pause},
		Ns:  ".", Mbox: ".", Minttl: ipv6Pause,
	}}
	var once sync.Once
	answered := make(chan struct{})
	answer := func(response *mDNS.Msg, err error) {
		once.Do(func() {
			close(answered)
			callback(response, err)
		})
	}
	go func() {
		for {
			select {
			case <-answered:
				return
			case <-time.After(patience):
				if hasIPv4() {
					answer(none, nil)
					return
				}
			}
		}
	}()
	ask(func(response *mDNS.Msg, err error) {
		empty := err == nil && response.Rcode == mDNS.RcodeSuccess && len(response.Answer) == 0 && len(response.Ns) == 0
		if empty || err != nil && hasIPv4() {
			response, err = none, nil
		}
		answer(response, err)
	})
}
