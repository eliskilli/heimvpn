// Package engine startet sing-box als Bibliothek, beschränkt auf die Teile, die HeimVPN braucht.
package engine

import (
	"context"
	"encoding/json"
	"fmt"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/adapter/service"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport"
	"github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing-box/protocol/hysteria2"
	"github.com/sagernet/sing-box/protocol/tun"
	"github.com/sagernet/sing-box/protocol/vless"
	_ "github.com/sagernet/sing-box/transport/v2rayquic"
	singjson "github.com/sagernet/sing/common/json"
)

const (
	// Host ist im Tunnel immer der Server, egal welches Netz auf beiden Seiten benutzt wird.
	Host = "10.255.77.1"
	// ProbePort ist der Messpunkt auf Host.
	ProbePort = 7

	PathHTTPS = "https"
	PathHTTP3 = "http3"
)

type M = map[string]any

// New baut eine sing-box-Instanz aus einer Konfiguration. Gestartet wird sie vom Aufrufer.
func New(ctx context.Context, config M) (*box.Box, error) {
	inbounds := inbound.NewRegistry()
	tun.RegisterInbound(inbounds)
	vless.RegisterInbound(inbounds)
	hysteria2.RegisterInbound(inbounds)

	outbounds := outbound.NewRegistry()
	direct.RegisterOutbound(outbounds)
	group.RegisterSelector(outbounds)
	vless.RegisterOutbound(outbounds)
	hysteria2.RegisterOutbound(outbounds)

	resolvers := dns.NewTransportRegistry()
	transport.RegisterUDP(resolvers)
	local.RegisterTransport(resolvers)

	ctx = box.Context(ctx, inbounds, outbounds, endpoint.NewRegistry(), resolvers, service.NewRegistry(), certificate.NewRegistry())
	raw, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	options, err := singjson.UnmarshalExtendedContext[option.Options](ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("Konfiguration: %w", err)
	}
	return box.New(box.Options{Options: options, Context: ctx})
}
