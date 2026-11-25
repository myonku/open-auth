package httpx

import (
	"context"
	"net/http"
	"net/netip"
	"strings"

	"open-auth/internal/config"
)

type clientIPKey struct{}

func WithClientIP(proxies []string, next http.Handler) http.Handler {
	trusted := make([]netip.Prefix, 0, len(proxies))
	for _, proxy := range proxies {
		network, err := config.TrustedProxy(proxy)
		if err == nil {
			trusted = append(trusted, network)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := forwardedClient(r, trusted)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientIPKey{}, ip)))
	})
}

func ClientIP(r *http.Request) string {
	if ip, _ := r.Context().Value(clientIPKey{}).(netip.Addr); ip.IsValid() {
		return ip.String()
	}
	return ""
}

func forwardedClient(r *http.Request, trusted []netip.Prefix) netip.Addr {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	client := peer.Addr().WithZone("").Unmap()
	contains := func(addr netip.Addr) bool {
		for _, network := range trusted {
			if network.Contains(addr) {
				return true
			}
		}
		return false
	}
	if !contains(client) {
		return client
	}
	// The direct peer vouches for the rightmost entry. Continue only through
	// configured proxies, and take the first address outside that boundary.
	headers := r.Header.Values("X-Forwarded-For")
	for index := len(headers) - 1; index >= 0; index-- {
		chain := strings.Split(headers[index], ",")
		for hop := len(chain) - 1; hop >= 0; hop-- {
			addr, err := netip.ParseAddr(strings.TrimSpace(chain[hop]))
			if err != nil || addr.Zone() != "" {
				return client
			}
			addr = addr.Unmap()
			if !contains(addr) {
				return addr
			}
		}
	}
	return client
}
