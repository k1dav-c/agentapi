package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/netguard"
)

// A launcher's URL comes from its host.* events, which any machine with the
// hub's secret can send, and the hub calls it with the launcher's token:
// starts, messages, and the stops reconcileLocked sends by itself. So the
// hub calls only http or https URLs without credentials in them, and never
// an address of its own machine's (loopback, unless Config.AllowLoopback)
// or the link (link-local, such as a cloud's metadata at 169.254.169.254),
// nor an unspecified one: checked in HostEvent for an address in the URL,
// and at every connection for the address a name resolves to. Private
// addresses stay allowed: the launchers are on the LAN, or a VPN.

// checkLauncherURL reports why the hub doesn't call raw, a launcher's URL,
// or nil.
func checkLauncherURL(raw string, allowLoopback bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("the launcher's URL %q doesn't parse: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("the launcher's URL %q isn't http or https", raw)
	}
	if u.User != nil {
		return fmt.Errorf("the launcher's URL %q has credentials in it", raw)
	}
	if u.Hostname() == "" {
		return fmt.Errorf("the launcher's URL %q names no host", raw)
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		return checkLauncherAddr(ip, allowLoopback)
	}
	return nil
}

// launcherPolicy is the addresses the hub connects to a launcher at.
func launcherPolicy(allowLoopback bool) netguard.Policy {
	return netguard.Policy{AllowLoopback: allowLoopback, LoopbackFlag: "--allow-loopback-launchers"}
}

// checkLauncherAddr reports why the hub doesn't connect to a launcher at
// ip, or nil.
func checkLauncherAddr(ip netip.Addr, allowLoopback bool) error {
	return launcherPolicy(allowLoopback).CheckAddr(ip)
}

// newLauncherClient is the client the hub calls the launchers with: it
// connects only to the addresses checkLauncherAddr allows, straight (not
// through the environment's proxy, which would connect for it), and
// follows no redirect: the launcher's API never redirects, and a redirect
// would take the request elsewhere. A redirect is the answer, which
// callLauncher reports as the launcher's failure.
func newLauncherClient(allowLoopback bool) *http.Client {
	return launcherPolicy(allowLoopback).Client(nil, 0)
}

// callLauncher calls h's launcher; an error answer becomes an Error with
// its status and code.
func (s *Service) callLauncher(ctx context.Context, h Host, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	// Also a URL kept before the hub checked it in HostEvent.
	if err := checkLauncherURL(h.URL, s.config.AllowLoopback); err != nil {
		return jsonapi.Errorf(http.StatusBadGateway, "host_unreachable", "the machine %s: %v", h.Hostname, err)
	}
	u, err := url.JoinPath(h.URL, "/")
	if err != nil {
		return err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(u, "/")+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+h.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	err = jsonapi.Do(s.config.HTTP, req, out)
	var refused *jsonapi.Error
	var failed *url.Error
	switch {
	case errors.As(err, &refused) && refused.Message != "":
		refused.Message = h.Hostname + ": " + refused.Message
		return refused
	case errors.As(err, &refused):
		return jsonapi.Errorf(http.StatusBadGateway, "host_failed", "the machine %s answered %d %s", h.Hostname, refused.Status, http.StatusText(refused.Status))
	case errors.As(err, &failed):
		// A call that never reached the launcher did nothing there; one
		// that got no answer may have.
		if op := (*net.OpError)(nil); errors.As(err, &op) && op.Op == "dial" {
			return jsonapi.Errorf(http.StatusBadGateway, "host_unreachable", "the machine %s: %v", h.Hostname, err)
		}
		return jsonapi.Errorf(http.StatusGatewayTimeout, "host_no_answer", "the machine %s didn't answer: %v", h.Hostname, err)
	}
	return err
}
