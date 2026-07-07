package demo

import (
	"fmt"

	"visual-network/internal/model"
)

// fakePayload builds a plausible-looking transport payload for the given
// protocol label, capped at model.MaxPayloadBytes bytes, so that -demo mode
// drives a convincing "data stream" visual without needing root/pcap access.
// It returns nil for protocols that realistically carry no data (ICMP).
func (g *Generator) fakePayload(proto string) []byte {
	switch proto {
	case "https", "quic":
		return g.fakeTLSRecord()
	case "http":
		return g.fakeHTTP()
	case "dns":
		return g.fakeDNSWire(dnsNames)
	case "mdns":
		return g.fakeDNSWire(mdnsNames)
	case "ssh":
		return g.fakeSSH()
	case "ntp":
		return g.fakeNTP()
	case "icmp":
		return nil
	default:
		return g.fakeGeneric()
	}
}

// fakeTLSRecord builds a TLS-record-looking payload: a 5-byte record header
// (content type + version + length) followed by crypto-random-looking bytes,
// mimicking either a handshake record or (more often, matching steady-state
// streaming/browsing traffic) an application-data record.
func (g *Generator) fakeTLSRecord() []byte {
	buf := make([]byte, 0, model.MaxPayloadBytes)
	if g.rng.Float64() < 0.15 {
		// Handshake record (e.g. ClientHello/ServerHello fragment); TLS
		// record-layer version is conventionally pinned to {3,1} here for
		// backwards compatibility even on modern TLS 1.3 connections.
		buf = append(buf, 0x16, 0x03, 0x01)
	} else {
		// Application data record.
		buf = append(buf, 0x17, 0x03, 0x03)
	}
	recordLen := 300 + g.rng.Intn(16000)
	buf = append(buf, byte(recordLen>>8), byte(recordLen))

	remaining := model.MaxPayloadBytes - len(buf)
	random := make([]byte, remaining)
	_, _ = g.rng.Read(random) // *rand.Rand.Read always succeeds
	return append(buf, random...)
}

var httpPaths = []string{
	"/api/v2/users/42/profile",
	"/api/v2/search?q=golang+networking",
	"/api/v1/orders/9981",
	"/static/js/app.bundle.js",
	"/static/css/main.css",
	"/index.html",
	"/favicon.ico",
	"/health",
	"/metrics",
	"/robots.txt",
}

var httpHosts = []string{
	"example.com",
	"api.example.org",
	"cdn.example.net",
	"legacy.example.com",
	"assets.example.io",
}

var userAgents = []string{
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36",
	"curl/8.4.0",
	"Go-http-client/1.1",
}

var httpStatuses = []string{
	"200 OK",
	"304 Not Modified",
	"404 Not Found",
	"500 Internal Server Error",
}

var httpContentTypes = []string{
	"text/html; charset=utf-8",
	"application/json",
	"image/png",
	"text/css",
	"application/javascript",
}

// fakeHTTP builds a real-looking readable HTTP/1.1 request or response,
// truncated to model.MaxPayloadBytes (mimicking a captured payload that's
// longer than the sample window).
func (g *Generator) fakeHTTP() []byte {
	var s string
	if g.rng.Float64() < 0.5 {
		path := httpPaths[g.rng.Intn(len(httpPaths))]
		host := httpHosts[g.rng.Intn(len(httpHosts))]
		ua := userAgents[g.rng.Intn(len(userAgents))]
		s = fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: %s\r\nAccept: */*\r\n\r\n", path, host, ua)
	} else {
		status := httpStatuses[g.rng.Intn(len(httpStatuses))]
		ct := httpContentTypes[g.rng.Intn(len(httpContentTypes))]
		length := 100 + g.rng.Intn(50000)
		s = fmt.Sprintf("HTTP/1.1 %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nServer: nginx\r\n\r\n", status, ct, length)
	}
	b := []byte(s)
	if len(b) > model.MaxPayloadBytes {
		b = b[:model.MaxPayloadBytes]
	}
	return b
}

// dnsNames and mdnsNames are label sequences (already split on '.') used to
// build plausible QNAMEs for regular DNS vs. mDNS ".local" traffic.
var dnsNames = [][]string{
	{"www", "google", "com"},
	{"api", "github", "com"},
	{"mail", "example", "com"},
	{"cdn", "cloudflare", "net"},
	{"time", "apple", "com"},
	{"pool", "ntp", "org"},
}

var mdnsNames = [][]string{
	{"media-box", "local"},
	{"workstation", "local"},
	{"printer", "local"},
	{"_googlecast", "_tcp", "local"},
	{"_airplay", "_tcp", "local"},
}

// fakeDNSWire builds a plausible DNS-wire-format-ish payload: a 12-byte
// header followed by a QNAME built from labels, QTYPE/QCLASS, and (for
// synthesized responses) a minimal answer record.
func (g *Generator) fakeDNSWire(names [][]string) []byte {
	labels := names[g.rng.Intn(len(names))]

	isResponse := g.rng.Float64() < 0.5
	var flags uint16 = 0x0100 // standard query, recursion desired
	var ancount uint16
	if isResponse {
		flags = 0x8180 // standard response, recursion available, no error
		ancount = 1
	}

	buf := make([]byte, 0, model.MaxPayloadBytes)
	buf = appendUint16(buf, uint16(g.rng.Intn(65536))) // transaction ID
	buf = appendUint16(buf, flags)
	buf = appendUint16(buf, 1)       // QDCOUNT
	buf = appendUint16(buf, ancount) // ANCOUNT
	buf = appendUint16(buf, 0)       // NSCOUNT
	buf = appendUint16(buf, 0)       // ARCOUNT

	for _, label := range labels {
		buf = append(buf, byte(len(label)))
		buf = append(buf, label...)
	}
	buf = append(buf, 0x00) // root terminator
	buf = appendUint16(buf, 1)
	buf = appendUint16(buf, 1)

	if isResponse && len(buf)+14 <= model.MaxPayloadBytes {
		buf = append(buf, 0xC0, 0x0C) // name compression pointer to the QNAME
		buf = appendUint16(buf, 1)    // TYPE A
		buf = appendUint16(buf, 1)    // CLASS IN
		ttl := 30 + g.rng.Intn(3600)
		buf = append(buf, byte(ttl>>24), byte(ttl>>16), byte(ttl>>8), byte(ttl))
		buf = appendUint16(buf, 4) // RDLENGTH
		ip := make([]byte, 4)
		_, _ = g.rng.Read(ip)
		buf = append(buf, ip...)
	}

	if len(buf) > model.MaxPayloadBytes {
		buf = buf[:model.MaxPayloadBytes]
	}
	return buf
}

func appendUint16(buf []byte, v uint16) []byte {
	return append(buf, byte(v>>8), byte(v))
}

var sshBanners = []string{
	"SSH-2.0-OpenSSH_9.6\r\n",
	"SSH-2.0-OpenSSH_8.9p1 Ubuntu-3ubuntu0.6\r\n",
	"SSH-2.0-libssh_0.10.6\r\n",
}

// fakeSSH occasionally emits the cleartext version banner exchanged at
// connection setup; otherwise it emits binary-ish bytes standing in for an
// encrypted transport packet (medium entropy: real ciphertext, but a smaller
// packet than a full TLS application-data record).
func (g *Generator) fakeSSH() []byte {
	if g.rng.Float64() < 0.2 {
		b := []byte(sshBanners[g.rng.Intn(len(sshBanners))])
		if len(b) > model.MaxPayloadBytes {
			b = b[:model.MaxPayloadBytes]
		}
		return b
	}
	n := 32 + g.rng.Intn(model.MaxPayloadBytes-32+1)
	buf := make([]byte, n)
	_, _ = g.rng.Read(buf)
	return buf
}

// fakeNTP builds a 48-byte NTP client/server packet: mostly zero-filled
// (as real NTP packets mostly are), with a plausible LI/VN/Mode byte, a few
// small header fields, and a pseudo-random transmit-timestamp tail.
func (g *Generator) fakeNTP() []byte {
	buf := make([]byte, 48)
	if g.rng.Float64() < 0.5 {
		buf[0] = 0x1B // LI=0, VN=3, Mode=3 (client)
	} else {
		buf[0] = 0x24 // LI=0, VN=4, Mode=4 (server)
	}
	buf[1] = byte(g.rng.Intn(16)) // stratum
	buf[2] = byte(g.rng.Intn(10)) // poll interval
	buf[3] = byte(g.rng.Intn(256))
	// Transmit timestamp (last 8 bytes) carries real entropy; everything
	// else in a typical NTP packet is zero or near-zero.
	_, _ = g.rng.Read(buf[40:48])
	return buf
}

// fakeGeneric produces a modestly-sized pseudo-random payload for protocols
// without a specific fake format (plain "tcp"/"udp"/"other" traffic).
func (g *Generator) fakeGeneric() []byte {
	n := 16 + g.rng.Intn(model.MaxPayloadBytes-16+1)
	buf := make([]byte, n)
	_, _ = g.rng.Read(buf)
	return buf
}
