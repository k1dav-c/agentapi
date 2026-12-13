package netguard

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The addresses a client connects to: any but the machine's own (unless
// allowed), the link's, none and multicast, also written as IPv4-mapped
// IPv6.
func TestCheckAddr(t *testing.T) {
	for addr, ok := range map[string]bool{
		"192.168.1.20":           true,
		"10.0.0.5":               true,
		"172.16.4.1":             true,
		"100.64.0.7":             true,
		"203.0.113.5":            true,
		"fd00::5":                true,
		"127.0.0.1":              false,
		"127.1.2.3":              false,
		"::1":                    false,
		"::ffff:127.0.0.1":       false,
		"169.254.169.254":        false,
		"::ffff:169.254.169.254": false,
		"fe80::1":                false,
		"0.0.0.0":                false,
		"0.1.2.3":                false,
		"::":                     false,
		"::ffff:0.0.0.0":         false,
		"224.0.0.1":              false,
		"ff02::1":                false,
	} {
		err := Policy{}.CheckAddr(netip.MustParseAddr(addr))
		assert.Equal(t, ok, err == nil, "%s: %v", addr, err)
	}
	allowed := Policy{AllowLoopback: true}
	assert.NoError(t, allowed.CheckAddr(netip.MustParseAddr("127.0.0.1")))
	assert.NoError(t, allowed.CheckAddr(netip.MustParseAddr("::ffff:127.0.0.1")))
	assert.Error(t, allowed.CheckAddr(netip.MustParseAddr("169.254.169.254")), "never")
	assert.Error(t, allowed.CheckAddr(netip.MustParseAddr("::")), "never")

	err := Policy{LoopbackFlag: "--allow-it"}.CheckAddr(netip.MustParseAddr("127.0.0.1"))
	var refused *RefusedError
	require.ErrorAs(t, err, &refused)
	assert.True(t, refused.Loopback)
	assert.Contains(t, err.Error(), "--allow-it")
	require.ErrorAs(t, Policy{}.CheckAddr(netip.MustParseAddr("169.254.169.254")), &refused)
	assert.False(t, refused.Loopback)
}

// A URL's hostname: an address as CheckAddr, localhost as loopback, any
// other name left to the connection.
func TestCheckHost(t *testing.T) {
	for host, ok := range map[string]bool{
		"pve-1.lan":       true,
		"example.com":     true,
		"192.168.1.20":    true,
		"localhost":       false,
		"LOCALHOST.":      false,
		"api.localhost":   false,
		"[::1]":           false,
		"169.254.169.254": false,
		"fe80::1%eth0":    false,
	} {
		err := Policy{}.CheckHost(host)
		assert.Equal(t, ok, err == nil, "%s: %v", host, err)
	}
	assert.NoError(t, Policy{AllowLoopback: true}.CheckHost("localhost"))
}

// The client checks the address it connects to, after a name resolved,
// and follows no redirect.
func TestClient(t *testing.T) {
	var calls atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	port := target.URL[strings.LastIndex(target.URL, ":"):]

	refused := Policy{LoopbackFlag: "--allow-it"}.Client(nil, 0)
	for _, u := range []string{target.URL, "http://localhost" + port, "http://[::ffff:127.0.0.1]" + port} {
		_, err := refused.Get(u)
		var r *RefusedError
		require.ErrorAs(t, err, &r, u)
		assert.True(t, r.Loopback)
	}
	assert.Zero(t, calls.Load(), "no connection reached it")

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirect.Close()
	allowed := Policy{AllowLoopback: true}.Client(nil, 0)
	resp, err := allowed.Get(redirect.URL)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusFound, resp.StatusCode, "the redirect is the answer")
	assert.Zero(t, calls.Load(), "not followed")

	resp, err = allowed.Get(target.URL)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, int32(1), calls.Load())
}

// Through a proxy, which may be on loopback (a VPN in userspace), the
// client connects to the proxy; the request's hostname is checked, as the
// proxy resolves names itself. A request at the proxy's own address isn't
// proxied, and is refused as any other.
func TestClientThroughProxy(t *testing.T) {
	var proxied atomic.Value
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Store(r.URL.String())
		_, _ = io.WriteString(w, "via proxy")
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	require.NoError(t, err)
	client := Policy{}.Client(func(r *http.Request) (*url.URL, error) {
		if r.URL.Hostname() == "127.0.0.1" {
			// As http.ProxyFromEnvironment: loopback isn't proxied.
			return nil, nil
		}
		return proxyURL, nil
	}, 0)

	resp, err := client.Get("http://192.168.77.1:3284/summary")
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	assert.Equal(t, "via proxy", string(body))
	assert.Equal(t, "http://192.168.77.1:3284/summary", proxied.Load())

	for _, u := range []string{"http://169.254.169.254/latest", "http://localhost:3284/", proxy.URL} {
		_, err := client.Get(u)
		var r *RefusedError
		assert.True(t, errors.As(err, &r), "%s: %v", u, err)
	}
}
