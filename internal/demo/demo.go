// Package demo produces synthetic network traffic that mimics the shape of
// real capture: a streaming session, periodic DNS lookups, an SSH trickle,
// occasional ICMP, and periodic bulk-download bursts, with a smoothly varying
// overall rate so the visualization looks alive.
package demo

import (
	"context"
	"math"
	"math/rand"
	"time"

	"visual-network/internal/geo"
	"visual-network/internal/model"
)

// localIP is the synthetic local machine address.
const localIP = "192.168.1.10"

// remote describes a synthetic peer and how its traffic behaves.
type remote struct {
	ip    string
	proto string
	port  int
}

var remotes = []remote{
	{"142.250.72.14", "https", 443}, // streaming CDN
	{"151.101.1.140", "https", 443}, // web
	{"140.82.113.4", "https", 443},  // git host
	{"1.1.1.1", "dns", 53},          // DNS resolver
	{"8.8.8.8", "dns", 53},          // DNS resolver
	{"192.168.1.1", "dns", 53},      // LAN router / DNS
	{"192.168.1.23", "ssh", 22},     // LAN box, SSH
	{"93.184.216.34", "http", 80},   // legacy http
	{"17.253.144.10", "ntp", 123},   // time server
	{"192.168.1.55", "quic", 443},   // LAN quic peer
	{"224.0.0.251", "mdns", 5353},   // multicast mDNS
}

// geoPtr is a small helper for building *float64 literals inline.
func geoPtr(v float64) *float64 { return &v }

// hostMeta hardcodes plausible geo/rdns metadata for the synthetic remotes
// above, keyed by IP, so that host/hosts messages and /api/host are fully
// populated in -demo mode without a real GeoIP database or network access.
// LAN peers (and the mDNS multicast address) are intentionally absent: their
// "lan" flag comes for free from geo.IsLAN, and they get no geo metadata.
var hostMeta = map[string]geo.Info{
	"142.250.72.14": { // streaming CDN (Google)
		Lat: geoPtr(37.4056), Lon: geoPtr(-122.0775),
		Country: "US", City: "Mountain View",
		RDNS: "lga25s71-in-f14.1e100.net",
	},
	"151.101.1.140": { // web (Fastly)
		Lat: geoPtr(-23.5505), Lon: geoPtr(-46.6333),
		Country: "BR", City: "São Paulo",
		RDNS: "151.101.1.140.fastly-sao.net",
	},
	"140.82.113.4": { // git host (GitHub)
		Lat: geoPtr(50.1109), Lon: geoPtr(8.6821),
		Country: "DE", City: "Frankfurt",
		RDNS: "lb-140-82-113-4.fra.github.com",
	},
	"1.1.1.1": { // DNS resolver (Cloudflare)
		Lat: geoPtr(37.7749), Lon: geoPtr(-122.4194),
		Country: "US", City: "San Francisco",
		RDNS: "one.one.one.one",
	},
	"8.8.8.8": { // DNS resolver (Google)
		Lat: geoPtr(35.6762), Lon: geoPtr(139.6503),
		Country: "JP", City: "Tokyo",
		RDNS: "dns.google",
	},
	"93.184.216.34": { // legacy http
		Lat: geoPtr(-33.8688), Lon: geoPtr(151.2093),
		Country: "AU", City: "Sydney",
		RDNS: "93-184-216-34.syd.example-cdn.net",
	},
	"17.253.144.10": { // time server (Apple)
		Lat: geoPtr(51.5074), Lon: geoPtr(-0.1278),
		Country: "GB", City: "London",
		RDNS: "time-ios.apple.com",
	},
	"192.168.1.1":  {RDNS: "router.lan"},
	"192.168.1.23": {RDNS: "workstation.lan"},
	"192.168.1.55": {RDNS: "media-box.lan"},
}

// Lookup implements geo.Source, supplying the hardcoded metadata above so
// the demo traffic is fully enriched without any external dependency.
func (g *Generator) Lookup(ip string) geo.Info {
	return hostMeta[ip]
}

// Generator emits synthetic packet events.
type Generator struct {
	events chan model.Packet
	rng    *rand.Rand
}

// New constructs a demo generator.
func New() *Generator {
	return &Generator{
		events: make(chan model.Packet, 4096),
		rng:    rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

// Events returns the channel of synthetic events.
func (g *Generator) Events() <-chan model.Packet { return g.events }

// LocalIPs returns the synthetic local addresses.
func (g *Generator) LocalIPs() []string { return []string{localIP} }

// Iface returns a synthetic interface name.
func (g *Generator) Iface() string { return "demo0" }

// Demo reports that this is synthetic traffic.
func (g *Generator) Demo() bool { return true }

// Run generates events until ctx is cancelled, then closes the events channel.
func (g *Generator) Run(ctx context.Context) error {
	defer close(g.events)

	// A short tick drives fine-grained emission; the number of events emitted
	// per tick follows a smoothly varying rate between ~20 and ~300 ev/s.
	const tick = 20 * time.Millisecond
	ticker := time.NewTicker(tick)
	defer ticker.Stop()

	start := time.Now()
	var bulkUntil time.Time
	nextBulk := start.Add(20 * time.Second)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C:
			// Smooth ebb-and-flow rate: baseline sine wave plus jitter.
			elapsed := now.Sub(start).Seconds()
			base := 160.0 + 120.0*math.Sin(elapsed/8.0)
			base += 30.0 * math.Sin(elapsed/1.7)
			if base < 20 {
				base = 20
			}
			if base > 300 {
				base = 300
			}

			// Kick off a bulk-download burst roughly every 20s.
			if now.After(nextBulk) {
				bulkUntil = now.Add(3 * time.Second)
				nextBulk = now.Add(time.Duration(18+g.rng.Intn(6)) * time.Second)
			}
			rate := base
			if now.Before(bulkUntil) {
				rate = math.Min(300, rate+180)
			}

			// Convert events/sec into events for this tick.
			count := rate * tick.Seconds()
			n := int(count)
			if g.rng.Float64() < (count - float64(n)) {
				n++
			}
			for i := 0; i < n; i++ {
				g.emit(ctx, now, now.Before(bulkUntil))
			}
		}
	}
}

// emit builds and sends a single synthetic event.
func (g *Generator) emit(ctx context.Context, now time.Time, bulk bool) {
	r := g.pick(bulk)

	// Direction: streaming/download is inbound-heavy; DNS/SSH/NTP requests are
	// outbound; mDNS multicast is lateral.
	var src, dst string
	var srcPort, dstPort int
	dir := "out"
	switch r.proto {
	case "mdns":
		src, dst = localIP, r.ip
		srcPort, dstPort = 5353, r.port
		dir = "lateral"
	case "https", "http", "quic":
		// Mostly inbound bytes (server -> us) during streaming/downloads.
		if g.rng.Float64() < 0.75 {
			src, dst = r.ip, localIP
			srcPort, dstPort = r.port, g.ephemeral()
			dir = "in"
		} else {
			src, dst = localIP, r.ip
			srcPort, dstPort = g.ephemeral(), r.port
			dir = "out"
		}
	default: // dns, ssh, ntp
		src, dst = localIP, r.ip
		srcPort, dstPort = g.ephemeral(), r.port
		dir = "out"
	}

	size := g.size(r.proto, bulk)

	ev := model.Packet{
		TS:      now.UnixMilli(),
		Src:     src,
		Dst:     dst,
		SrcPort: srcPort,
		DstPort: dstPort,
		Proto:   r.proto,
		Size:    size,
		Dir:     dir,
		Payload: g.fakePayload(r.proto),
	}
	select {
	case g.events <- ev:
	case <-ctx.Done():
	default:
		// Drop rather than block if no consumer is keeping up.
	}
}

// pick chooses a remote peer, biased toward streaming during bulk windows and
// toward a realistic protocol mix otherwise.
func (g *Generator) pick(bulk bool) remote {
	if bulk && g.rng.Float64() < 0.7 {
		return remotes[0] // streaming CDN carries the bulk traffic
	}
	// Weighted-ish selection: https dominates, dns is frequent, others rarer.
	roll := g.rng.Float64()
	switch {
	case roll < 0.55:
		// pick among the https/quic/http peers
		httpsPeers := []remote{remotes[0], remotes[1], remotes[2], remotes[9]}
		return httpsPeers[g.rng.Intn(len(httpsPeers))]
	case roll < 0.80:
		dnsPeers := []remote{remotes[3], remotes[4], remotes[5]}
		return dnsPeers[g.rng.Intn(len(dnsPeers))]
	case roll < 0.90:
		return remotes[6] // ssh trickle
	case roll < 0.95:
		return remotes[7] // legacy http
	case roll < 0.98:
		return remotes[10] // mdns
	default:
		return remotes[8] // ntp
	}
}

// size returns a randomized packet size in the 60–1500 byte range, skewed
// large for bulk/streaming and small for control protocols.
func (g *Generator) size(proto string, bulk bool) int {
	switch proto {
	case "dns", "mdns", "ntp":
		return 60 + g.rng.Intn(140) // small query/response
	case "ssh":
		return 60 + g.rng.Intn(200)
	case "https", "http", "quic":
		if bulk {
			return 1200 + g.rng.Intn(300) // near-MTU during downloads
		}
		return 200 + g.rng.Intn(1300)
	default:
		return 60 + g.rng.Intn(1440)
	}
}

// ephemeral returns a random ephemeral client port.
func (g *Generator) ephemeral() int { return 49152 + g.rng.Intn(16000) }
