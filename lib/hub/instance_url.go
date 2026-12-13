package hub

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/netguard"
)

// An instance's URL comes from its instance.* events, which any machine
// with the hub's secret can send, or from a signed-in user who adds it;
// the hub reads its summaries there and proxies the chat to it, with the
// instance's token or the hub's --instance-token. So the hub reaches only
// http or https URLs without credentials, a query or a fragment (which
// would swallow the path the hub adds), and never the link (link-local,
// such as a cloud's metadata at 169.254.169.254), an unspecified address,
// or its own machine (loopback) unless --allow-loopback-instances: checked
// for the URL before every request (checkInstanceURL), and at every
// connection for the address a name resolves to (newInstanceClient).
// Private addresses stay allowed: the instances are on the LAN, or a VPN.

// loopbackInstancesFlag is the flag that lets the hub reach instances on
// its own machine.
const loopbackInstancesFlag = "--allow-loopback-instances"

// instancePolicy is the addresses the hub connects to an instance at.
func instancePolicy(allowLoopback bool) netguard.Policy {
	return netguard.Policy{AllowLoopback: allowLoopback, LoopbackFlag: loopbackInstancesFlag}
}

// newInstanceClient is how the hub reaches the instances by default: the
// environment's proxy, http.DefaultTransport's limits on connecting (a
// dial and TLS handshake that time out, keep-alives, idle connections), so
// an instance that doesn't answer a SYN doesn't keep a watch or a proxied
// request waiting for the system's TCP timeout, only the addresses policy
// allows, and no redirect. A response's headers must come within 15
// seconds; its body has no limit, since the summary streams and the
// proxy's event streams stay open.
func newInstanceClient(policy netguard.Policy) *http.Client {
	return policy.Client(http.ProxyFromEnvironment, 15*time.Second)
}

// newTransport is how the hub reaches the services it calls by its own
// configuration (the push services, OpenRouter): the environment's proxy
// and newInstanceClient's limits, without its address checks.
func newTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyFromEnvironment
	transport.ResponseHeaderTimeout = 15 * time.Second
	return transport
}

// checkInstanceURL reports why the hub doesn't reach an instance at raw,
// its base URL, or nil. A *netguard.RefusedError is an address the hub
// refuses; Loopback when --allow-loopback-instances would allow it.
func (h *Hub) checkInstanceURL(raw string) error {
	if err := checkInstanceURLSyntax(raw); err != nil {
		return err
	}
	u, _ := url.Parse(raw)
	return instancePolicy(h.config.AllowLoopbackInstances).CheckHost(u.Hostname())
}

// checkInstanceURLSyntax reports why raw isn't an instance's base URL the
// hub adds a path to: http or https, a host, and no credentials, query or
// fragment.
func checkInstanceURLSyntax(raw string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return fmt.Errorf("the instance's URL %q doesn't parse", raw)
	case u.Scheme != "http" && u.Scheme != "https":
		return fmt.Errorf("the instance's URL %q isn't http or https", raw)
	case u.User != nil:
		return fmt.Errorf("the instance's URL %q has credentials in it", raw)
	case u.Hostname() == "":
		return fmt.Errorf("the instance's URL %q names no host", raw)
	case strings.ContainsAny(raw, "?#"):
		// Also an empty one ("...#"), which url.Parse drops.
		return fmt.Errorf("the instance's URL %q has a query or a fragment", raw)
	}
	return nil
}

// refusedLoopback reports whether err is only that the instance is on the
// hub's machine, which --allow-loopback-instances allows.
func refusedLoopback(err error) bool {
	var refused *netguard.RefusedError
	return errors.As(err, &refused) && refused.Loopback
}

// refusedAddress reports whether err is an address the hub refuses, at
// the URL or at the connection.
func refusedAddress(err error) bool {
	var refused *netguard.RefusedError
	return errors.As(err, &refused)
}
