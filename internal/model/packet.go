// Package model holds the data types shared between the traffic sources
// (live capture and demo generator) and the WebSocket server.
package model

// MaxPayloadBytes caps how many bytes of a packet's transport-layer payload
// a source (capture or demo) may attach to a Packet, and thus how much data
// is available to the server for payload sampling and entropy computation.
const MaxPayloadBytes = 96

// Packet is a single observed network packet event. It is emitted by a
// traffic source on a channel and marshalled directly into the "packets"
// WebSocket message, so the JSON tags are part of the wire contract.
type Packet struct {
	TS      int64  `json:"ts"`      // Unix milliseconds
	Src     string `json:"src"`     // source IP
	Dst     string `json:"dst"`     // destination IP
	SrcPort int    `json:"srcPort"` // source port (0 for ICMP)
	DstPort int    `json:"dstPort"` // destination port (0 for ICMP)
	Proto   string `json:"proto"`   // protocol label, see server contract
	Size    int    `json:"size"`    // bytes on the wire
	Dir     string `json:"dir"`     // "in" | "out" | "lateral"

	// Payload holds up to the first MaxPayloadBytes bytes of the
	// transport-layer payload (TCP/UDP data after headers), for payload
	// sampling. It is nil when the packet carries no payload (e.g. ICMP,
	// empty ACKs) or when the source doesn't capture payloads. It is not
	// part of the "packets" WebSocket message (see the json:"-" tag): the
	// server samples and re-encodes a subset of packets into the separate
	// "payloads" message instead.
	Payload []byte `json:"-"`
}

// Source is anything that produces a stream of Packet events and knows the
// local machine's addressing context. Both the live capture engine and the
// demo generator implement it.
type Source interface {
	// Events returns the channel of packet events. It is closed when Run
	// returns.
	Events() <-chan Packet
	// LocalIPs returns the local machine's IP addresses on the capture
	// interface (used for the hello message and direction classification).
	LocalIPs() []string
	// Iface returns the name of the interface being observed.
	Iface() string
	// Demo reports whether this is synthetic traffic.
	Demo() bool
}
