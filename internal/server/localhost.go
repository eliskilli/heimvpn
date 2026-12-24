package server

import (
	"context"
	"net"

	"github.com/sagernet/sing-box/adapter"
	tun "github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// localhostGuard hält UDP-Pakete von Diensten fern, die nur auf localhost des Servers lauschen. Die Regeln in config
// sehen nur das erste Paket einer UDP-Sitzung, jedes weitere darf aber ein eigenes Ziel haben.
type localhostGuard struct{}

func (localhostGuard) RoutedConnection(_ context.Context, conn net.Conn, _ adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) net.Conn {
	return conn
}

func (localhostGuard) RoutedPacketConnection(_ context.Context, conn N.PacketConn, metadata adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) N.PacketConn {
	return &guardedPacketConn{conn, metadata.Destination}
}

func (localhostGuard) RoutedFlow(context.Context, adapter.InboundContext, adapter.Rule, adapter.Outbound) tun.FlowTracker {
	return nil
}

type guardedPacketConn struct {
	N.PacketConn
	checked M.Socksaddr // Ziel, das die Regeln schon geprüft haben. Nur dieses darf ein Name sein.
}

func (c *guardedPacketConn) ReadPacket(buffer *buf.Buffer) (M.Socksaddr, error) {
	for {
		start := buffer.Start()
		destination, err := c.PacketConn.ReadPacket(buffer)
		if err != nil || destination == c.checked || reachable(destination) {
			return destination, err
		}
		buffer.Resize(start, 0)
	}
}

// Beim Schreiben darf die Bibliothek diese Hülle überspringen, beim Lesen nicht.
func (c *guardedPacketConn) Upstream() any           { return c.PacketConn }
func (c *guardedPacketConn) WriterReplaceable() bool { return true }

func reachable(destination M.Socksaddr) bool {
	address := destination.Addr.Unmap()
	return address.IsValid() && !address.IsLoopback() && !address.IsUnspecified()
}
