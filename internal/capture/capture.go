// Package capture implements the live packet-capture engine. It opens a
// libpcap handle on a network interface, decodes the Ethernet/IP/transport
// layers of each packet, classifies it into a protocol label and direction,
// and emits model.Packet events on a channel.
package capture

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/google/gopacket/pcap"

	"visual-network/internal/model"
)

const (
	snapLen     = 1600
	promiscuous = false
	// readTimeout bounds how long pcap blocks in a single read so the
	// capture loop can observe context cancellation promptly.
	readTimeout = 250 * time.Millisecond
)

// Engine captures live traffic from a single interface.
type Engine struct {
	iface    string
	localIPs []string
	localSet map[string]bool
	handle   *pcap.Handle
	events   chan model.Packet
}

// New selects an interface (auto-picking the first non-loopback, up interface
// with an address when iface is empty), resolves the local IPs on it, and
// opens the pcap handle. A non-nil error from opening the handle typically
// means insufficient privileges; the returned error is descriptive.
func New(iface string) (*Engine, error) {
	name, err := resolveIface(iface)
	if err != nil {
		return nil, err
	}

	localIPs := interfaceIPs(name)

	handle, err := pcap.OpenLive(name, snapLen, promiscuous, readTimeout)
	if err != nil {
		return nil, fmt.Errorf("opening capture on %q: %w\n"+
			"Live capture on macOS requires elevated privileges. "+
			"Try running with sudo, or use -demo for synthetic traffic.", name, err)
	}

	localSet := make(map[string]bool, len(localIPs))
	for _, ip := range localIPs {
		localSet[ip] = true
	}

	return &Engine{
		iface:    name,
		localIPs: localIPs,
		localSet: localSet,
		handle:   handle,
		events:   make(chan model.Packet, 4096),
	}, nil
}

// Events returns the channel of decoded packet events.
func (e *Engine) Events() <-chan model.Packet { return e.events }

// LocalIPs returns the local machine's IPs on the capture interface.
func (e *Engine) LocalIPs() []string { return e.localIPs }

// Iface returns the interface name being captured.
func (e *Engine) Iface() string { return e.iface }

// Demo reports whether this is synthetic traffic. It never is.
func (e *Engine) Demo() bool { return false }

// Run reads packets until ctx is cancelled, decoding and emitting each on the
// events channel. It closes the events channel and the pcap handle on return.
func (e *Engine) Run(ctx context.Context) error {
	defer close(e.events)
	defer e.handle.Close()

	src := gopacket.NewPacketSource(e.handle, e.handle.LinkType())
	src.NoCopy = true
	packets := src.Packets()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case pkt, ok := <-packets:
			if !ok {
				return nil
			}
			ev, valid := e.decode(pkt)
			if !valid {
				continue
			}
			select {
			case e.events <- ev:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// decode extracts an event from a gopacket.Packet. It returns false when the
// packet carries no IP layer we care about.
func (e *Engine) decode(pkt gopacket.Packet) (model.Packet, bool) {
	var src, dst string
	switch {
	case pkt.Layer(layers.LayerTypeIPv4) != nil:
		ip := pkt.Layer(layers.LayerTypeIPv4).(*layers.IPv4)
		src, dst = ip.SrcIP.String(), ip.DstIP.String()
	case pkt.Layer(layers.LayerTypeIPv6) != nil:
		ip := pkt.Layer(layers.LayerTypeIPv6).(*layers.IPv6)
		src, dst = ip.SrcIP.String(), ip.DstIP.String()
	default:
		return model.Packet{}, false
	}

	base := "other"
	var srcPort, dstPort int
	switch {
	case pkt.Layer(layers.LayerTypeTCP) != nil:
		tcp := pkt.Layer(layers.LayerTypeTCP).(*layers.TCP)
		base = "tcp"
		srcPort, dstPort = int(tcp.SrcPort), int(tcp.DstPort)
	case pkt.Layer(layers.LayerTypeUDP) != nil:
		udp := pkt.Layer(layers.LayerTypeUDP).(*layers.UDP)
		base = "udp"
		srcPort, dstPort = int(udp.SrcPort), int(udp.DstPort)
	case pkt.Layer(layers.LayerTypeICMPv4) != nil, pkt.Layer(layers.LayerTypeICMPv6) != nil:
		base = "icmp"
	}

	md := pkt.Metadata()
	ts := md.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	size := md.Length
	if size == 0 {
		size = len(pkt.Data())
	}

	return model.Packet{
		TS:      ts.UnixMilli(),
		Src:     src,
		Dst:     dst,
		SrcPort: srcPort,
		DstPort: dstPort,
		Proto:   classify(base, srcPort, dstPort),
		Size:    size,
		Dir:     e.direction(src, dst),
		Payload: transportPayload(pkt),
	}, true
}

// transportPayload extracts up to model.MaxPayloadBytes of the
// transport-layer payload (the bytes after the TCP/UDP header) from a
// decoded packet, or nil if the packet has no application-layer payload. The
// returned slice is a fresh copy: pkt is decoded with gopacket's NoCopy mode,
// so its backing array is only valid until the next read.
func transportPayload(pkt gopacket.Packet) []byte {
	app := pkt.ApplicationLayer()
	if app == nil {
		return nil
	}
	data := app.Payload()
	if len(data) == 0 {
		return nil
	}
	if len(data) > model.MaxPayloadBytes {
		data = data[:model.MaxPayloadBytes]
	}
	out := make([]byte, len(data))
	copy(out, data)
	return out
}

// direction classifies a packet relative to the local machine's IPs.
func (e *Engine) direction(src, dst string) string {
	srcLocal := e.localSet[src]
	dstLocal := e.localSet[dst]
	switch {
	case dstLocal && !srcLocal:
		return "in"
	case srcLocal && !dstLocal:
		return "out"
	default:
		return "lateral"
	}
}

// resolveIface returns the requested interface name, or auto-picks the first
// non-loopback, up interface that has an IP address.
func resolveIface(want string) (string, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", fmt.Errorf("listing interfaces: %w", err)
	}
	if want != "" {
		for _, ifi := range ifaces {
			if ifi.Name == want {
				return want, nil
			}
		}
		return "", fmt.Errorf("interface %q not found", want)
	}
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil || len(addrs) == 0 {
			continue
		}
		return ifi.Name, nil
	}
	return "", fmt.Errorf("no suitable non-loopback interface found; specify one with -iface")
}

// interfaceIPs returns the unicast IP addresses assigned to the named
// interface.
func interfaceIPs(name string) []string {
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return nil
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return nil
	}
	var ips []string
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			ips = append(ips, ipn.IP.String())
		}
	}
	return ips
}
