package utils

import "net/netip"

// AddressBucket groups addresses for limits: one IPv6 connection owns a whole
// /64, so counting single addresses would limit nothing there.
func AddressBucket(addr string) string {
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return addr
	}
	if ip.Is6() && !ip.Is4In6() {
		if p, err := ip.Prefix(64); err == nil {
			return p.String()
		}
	}
	return ip.Unmap().String()
}
