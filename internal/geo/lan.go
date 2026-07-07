package geo

import "net"

// IsLAN reports whether ip is a private/local-use address: RFC1918 IPv4,
// IPv6 unique-local, link-local (v4 or v6), multicast, or the IPv4 limited
// broadcast address. It returns false for anything it can't parse, and for
// ordinary public unicast addresses.
func IsLAN(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return true
	}

	if ip4 := ip.To4(); ip4 != nil {
		switch {
		case ip4[0] == 10:
			return true
		case ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31:
			return true
		case ip4[0] == 192 && ip4[1] == 168:
			return true
		case ip4[0] == 255 && ip4[1] == 255 && ip4[2] == 255 && ip4[3] == 255:
			return true // limited broadcast
		}
		return false
	}

	// IPv6 unique local addresses, fc00::/7.
	return ip[0]&0xfe == 0xfc
}
