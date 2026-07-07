package capture

// classify maps a base transport protocol ("tcp", "udp", "icmp", "other")
// and the src/dst ports to one of the well-known protocol labels used by the
// visualization frontend.
func classify(base string, srcPort, dstPort int) string {
	has := func(p int) bool { return srcPort == p || dstPort == p }
	switch {
	case base == "icmp":
		return "icmp"
	case has(53):
		return "dns"
	case has(5353):
		return "mdns"
	case has(123):
		return "ntp"
	case has(22):
		return "ssh"
	case has(443) && base == "udp":
		return "quic"
	case has(443):
		return "https"
	case has(80):
		return "http"
	case base == "tcp":
		return "tcp"
	case base == "udp":
		return "udp"
	default:
		return "other"
	}
}
