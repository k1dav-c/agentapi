// Package netguard keeps the hub's requests to addresses that others name
// off the hub's own machine and the link. Those URLs are a launcher's in
// its host.* events, an instance's in its instance.* events, or one a
// signed-in user adds. Any machine with the hub's secret signs those
// events, and the hub sends a token with each request. Standard library
// only.
//
// A [Policy] refuses loopback (unless [Policy].AllowLoopback; a refusal
// names [Policy].LoopbackFlag), link-local (a cloud's metadata at
// 169.254.169.254, fe80::/10), unspecified (and 0.0.0.0/8) and multicast
// addresses.
// [Policy.CheckAddr] checks an address, IPv4-mapped ones unmapped first, and
// [Policy.CheckHost] a URL's hostname, localhost included. [Policy.Client]
// checks every connection in the dialer's Control, after a name is
// resolved, so a DNS change can't get around it; it follows no redirect.
// With a proxy it checks each request's hostname and lets the connection
// to the proxy itself be on loopback. Private addresses stay allowed: the
// machines are on the LAN, or a VPN.
//
// lib/dispatch uses it for the launchers (--allow-loopback-launchers) and
// lib/hub for the instances (--allow-loopback-instances).
package netguard
