package packages

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var cnbNonPublicRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func cnbPublicIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() {
		return false
	}
	for _, prefix := range cnbNonPublicRanges {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}
func validateCNBDownloadURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("CNB download requires HTTPS without credentials or fragments")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !cnbPublicIP(ip) {
		return fmt.Errorf("CNB download destination must be public")
	}
	return nil
}

// Resolve once and dial the validated addresses directly, preventing DNS
// rebinding between a preflight lookup and the actual HTTPS connection.
func dialCNBPublic(ctx context.Context, network, address string, resolve func(context.Context, string) ([]net.IPAddr, error), dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addresses) == 0 {
		return nil, fmt.Errorf("CNB destination has no addresses")
	}
	for _, a := range addresses {
		if !cnbPublicIP(a.IP) {
			return nil, fmt.Errorf("CNB destination resolves to a non-public address")
		}
	}
	var last error
	for _, a := range addresses {
		conn, err := dial(ctx, network, net.JoinHostPort(a.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}
func newCNBHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{Proxy: nil, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 30 * time.Second, ResponseHeaderTimeout: 120 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return dialCNBPublic(ctx, network, address, net.DefaultResolver.LookupIPAddr, dialer.DialContext)
		}}
	return &http.Client{Timeout: timeout, Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("too many CNB redirects")
		}
		// No ambient authorization is ever needed for public snapshot artifacts.
		for key := range req.Header {
			if strings.EqualFold(key, "Authorization") || strings.EqualFold(key, "Proxy-Authorization") {
				req.Header.Del(key)
			}
		}
		return validateCNBDownloadURL(req.URL.String())
	}}
}
