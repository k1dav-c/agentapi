// Package netguard keeps the hub's requests to addresses that others name
// (a launcher's URL in its host.* events, an instance's in its instance.*
// events, or a URL a signed-in user adds) off the hub's own machine and
// the link: any machine with the hub's secret signs those events, and the
// hub sends a token with each request. It refuses loopback (unless
// allowed), link-local (a cloud's metadata at 169.254.169.254, fe80::/10),
// unspecified and multicast addresses, checked for an address in the URL
// and at every connection for the address a name resolves to, so a DNS
// change can't get around it. Private addresses stay allowed: the
// machines are on the LAN, or a VPN. Standard library only.
package netguard

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Policy is which addresses a client may connect to.
type Policy struct {
	// AllowLoopback lets it connect to the machine's own loopback
	// addresses (127.0.0.0/8, ::1, the name localhost).
	AllowLoopback bool
	// LoopbackFlag names the flag that sets AllowLoopback, which a refusal
	// of a loopback address tells to set, such as
	// "--allow-loopback-launchers".
	LoopbackFlag string
}

// RefusedError is an address the policy refuses.
type RefusedError struct {
	// Addr is the address, or the name (localhost).
	Addr string
	// Loopback reports whether it is the machine's own, which the policy's
	// flag allows.
	Loopback bool
	reason   string
}

func (e *RefusedError) Error() string { return e.Addr + " " + e.reason }

// CheckAddr reports why the policy doesn't connect to ip, or nil.
func (p Policy) CheckAddr(ip netip.Addr) error {
	ip = ip.Unmap()
	switch {
	case ip.IsLoopback() && !p.AllowLoopback:
		return p.loopback(ip.String())
	case ip.IsUnspecified() || (ip.Is4() && ip.As4()[0] == 0):
		return &RefusedError{Addr: ip.String(), reason: "is no machine's address"}
	case ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast():
		return &RefusedError{Addr: ip.String(), reason: "is link-local"}
	case ip.IsMulticast():
		return &RefusedError{Addr: ip.String(), reason: "is a multicast address"}
	}
	return nil
}

// CheckHost reports why the policy doesn't connect to host, a URL's
// hostname, or nil: an address it refuses, or localhost (and its
// subdomains, which resolve to loopback by RFC 6761) without
// AllowLoopback. Another name is checked where it resolves to, at the
// connection.
func (p Policy) CheckHost(host string) error {
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		return p.CheckAddr(ip)
	}
	if (host == "localhost" || strings.HasSuffix(host, ".localhost")) && !p.AllowLoopback {
		return p.loopback(host)
	}
	return nil
}

func (p Policy) loopback(addr string) error {
	reason := "is the hub's own machine (loopback)"
	if p.LoopbackFlag != "" {
		reason += ": start the hub with " + p.LoopbackFlag + " to reach it"
	}
	return &RefusedError{Addr: addr, Loopback: true, reason: reason}
}

// Client is a client that connects only to the addresses p allows and
// follows no redirect: a redirect would take the request, and its token,
// elsewhere; the caller gets the redirect as the answer. proxy, when set,
// picks a proxy for each request (http.ProxyFromEnvironment); without it
// the client connects straight. A proxied request's hostname is checked
// (CheckHost) but not where the proxy resolves a name to: the proxy
// connects for it. responseHeaderTimeout, when set, bounds the wait for an
// answer's headers.
func (p Policy) Client(proxy func(*http.Request) (*url.URL, error), responseHeaderTimeout time.Duration) *http.Client {
	return &http.Client{
		Transport: p.Transport(proxy, responseHeaderTimeout),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Transport is Client's transport: http.DefaultTransport's limits on
// connecting, with every connection checked.
func (p Policy) Transport(proxy func(*http.Request) (*url.URL, error), responseHeaderTimeout time.Duration) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = responseHeaderTimeout
	guarded := p.dialer()
	if proxy == nil {
		transport.Proxy = nil
		transport.DialContext = guarded.DialContext
		return transport
	}
	// The proxies' addresses, which the transport dials for a proxied
	// request: a proxy may be on loopback (a VPN in userspace), so those
	// connections may be to loopback, though never to the link.
	var proxies sync.Map
	toProxy := Policy{AllowLoopback: true}.dialer()
	transport.Proxy = func(req *http.Request) (*url.URL, error) {
		// Every request, also one at the proxy's own address, which isn't
		// proxied but would be dialed as the proxy.
		if err := p.CheckHost(req.URL.Hostname()); err != nil {
			return nil, err
		}
		u, err := proxy(req)
		if u != nil && err == nil {
			proxies.Store(proxyAddr(u), true)
		}
		return u, err
	}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if _, ok := proxies.Load(address); ok {
			return toProxy.DialContext(ctx, network, address)
		}
		return guarded.DialContext(ctx, network, address)
	}
	return transport
}

// dialer connects only to the addresses p allows, checked on the address
// it connects to, after any name is resolved: every connection, also
// after a DNS change.
func (p Policy) dialer() *net.Dialer {
	return &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			addr, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("the address %s: %w", address, err)
			}
			return p.CheckAddr(addr.Addr())
		},
	}
}

// proxyAddr is the host:port the transport dials for the proxy u, with the
// port of its scheme when u has none.
func proxyAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}
