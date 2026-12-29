// Package gidora integrates Servidora incidents and problems with Gidora.
package gidora

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// ErrAddressBlocked is returned when an outbound connection resolves to a
// disallowed address (for example loopback, private LAN, or cloud metadata).
var ErrAddressBlocked = errors.New("that address is not allowed")

func prefixes(list ...string) (all []netip.Prefix) {
	for _, s := range list {
		all = append(all, netip.MustParsePrefix(s))
	}
	return all
}

// Special ranges that net/netip considers global unicast, plus documentation
// and CGNAT ranges. Derived from occupysaas/gidora internal/outbound (Apache-2.0,
// commit 5da5a7d42c2f0ffd2249a2d5d2c9553ac00f51dd).
var special = prefixes(
	"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
	"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
)

var globalIPv6 = netip.MustParsePrefix("2000::/3")

// Cloud metadata and NAT64 endpoints that must never be opened implicitly by a
// wider CIDR allowlist.
var metadata = prefixes(
	"64:ff9b::/96", "64:ff9b:1::/48",
	"169.254.0.0/16", "fe80::/10",
	"100.100.100.200/32", "168.63.129.16/32", "fd00:ec2::254/128",
)

func within(all []netip.Prefix, ip netip.Addr) bool {
	for _, p := range all {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// Public reports whether ip is a public internet address.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && ip.Zone() == "" &&
		(ip.Is4() || globalIPv6.Contains(ip)) && !within(special, ip)
}

// Networks are extra CIDRs that an operator allows Servidora to reach when
// connecting to a self-hosted Gidora instance on a private network.
type Networks []netip.Prefix

// ReadNetworks parses comma- or space-separated CIDRs such as
// "10.0.0.0/8,fd00:1::/64".
func ReadNetworks(text string) (Networks, error) {
	var n Networks
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' }) {
		p, err := netip.ParsePrefix(part)
		if err != nil || p.Addr().Is4In6() {
			return nil, fmt.Errorf("%q is not a network such as 10.0.0.0/8", part)
		}
		n = append(n, p.Masked())
	}
	return n, nil
}

// Listed reports whether ip is explicitly allowed by n, without implicitly
// exposing cloud metadata endpoints via a broad range.
func (n Networks) Listed(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range n {
		if !p.Contains(ip) {
			continue
		}
		open := true
		for _, m := range metadata {
			if m.Contains(ip) && !(m.Bits() <= p.Bits() && m.Contains(p.Addr())) {
				open = false
			}
		}
		if open {
			return true
		}
	}
	return false
}

// Allows reports whether outbound traffic to ip is permitted.
func (n Networks) Allows(ip netip.Addr) bool {
	return n.Listed(ip) || (Public(ip) && !within(metadata, ip.Unmap()))
}

// ValidateBaseURL checks and normalizes a Gidora base URL. It requires http or
// https, a host, and no embedded credentials, query string, or fragment.
func ValidateBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("Enter the Gidora address.")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("Enter an address such as https://gidora.example.com.")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("The address must start with https:// or http://.")
	}
	if u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("Enter an address such as https://gidora.example.com, without credentials or a query.")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

// SafeIssueURL constructs the browser link to an issue in Gidora.
func SafeIssueURL(baseURL, issueKey string) string {
	clean, err := ValidateBaseURL(baseURL)
	if err != nil || strings.TrimSpace(issueKey) == "" {
		return ""
	}
	return clean + "/browse/" + url.PathEscape(strings.TrimSpace(issueKey))
}

func newHTTPClient(allowed Networks, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout: 3 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			to, err := netip.ParseAddrPort(address)
			if err != nil {
				return ErrAddressBlocked
			}
			if !allowed.Allows(to.Addr()) {
				return ErrAddressBlocked
			}
			return nil
		},
	}
	transport := &http.Transport{
		DialContext:            dialer.DialContext,
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    3 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
		MaxIdleConns:           10,
		IdleConnTimeout:        time.Minute,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirects are not followed")
		},
	}
}
