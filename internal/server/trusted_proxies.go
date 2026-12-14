package server

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

// TrustedProxies is the immutable set of reverse proxies configured by the
// administrator. An empty set means that no forwarding headers are trusted.
type TrustedProxies struct {
	prefixes []netip.Prefix
}

func NewTrustedProxies(entries []string) (TrustedProxies, error) {
	proxies := TrustedProxies{prefixes: make([]netip.Prefix, 0, len(entries))}
	for i, entry := range entries {
		if addr, err := netip.ParseAddr(entry); err == nil {
			if addr.Zone() != "" {
				return TrustedProxies{}, fmt.Errorf("server.trusted_proxies[%d]: scoped IP addresses are not supported", i)
			}
			addr = addr.Unmap()
			proxies.prefixes = append(proxies.prefixes, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return TrustedProxies{}, fmt.Errorf("server.trusted_proxies[%d]: invalid IP address or CIDR", i)
		}
		// Treat IPv4-mapped IPv6 addresses and their IPv4 equivalents as
		// the same client/proxy identity, including mapped IPv4 CIDRs.
		if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		proxies.prefixes = append(proxies.prefixes, prefix.Masked())
	}
	return proxies, nil
}

func (p TrustedProxies) contains(ip netip.Addr) bool {
	for _, prefix := range p.prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// ClientIP identifies the peer from RemoteAddr. Only a trusted immediate peer
// may supply X-Forwarded-For. Follow that chain from right to left, stopping
// at the first untrusted address. Anything further left was supplied by an
// untrusted party and is irrelevant. Trusted proxies must replace or append
// the actual upstream peer address, not merely pass through client headers.
//
// A malformed address in the trusted portion of the chain is an error, not
// permission to use an attacker-chosen address. With no forwarding header,
// use the actual peer. Other client-address headers are not authoritative.
func (p TrustedProxies) ClientIP(r *http.Request) (netip.Addr, error) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("invalid HTTP peer address")
	}
	ip := peer.Addr().WithZone("").Unmap()
	if !p.contains(ip) {
		return ip, nil
	}

	headers := r.Header.Values("X-Forwarded-For")
	for i := len(headers) - 1; i >= 0; i-- {
		addresses := strings.Split(headers[i], ",")
		for j := len(addresses) - 1; j >= 0; j-- {
			hop, err := netip.ParseAddr(strings.TrimSpace(addresses[j]))
			if err != nil || hop.Zone() != "" {
				return netip.Addr{}, fmt.Errorf("invalid trusted X-Forwarded-For chain")
			}
			ip = hop.Unmap()
			if !p.contains(ip) {
				return ip, nil
			}
		}
	}
	return ip, nil
}
