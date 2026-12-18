// Package netaddr finds this machine's IPv4 addresses, with the standard
// library only.
//
// [Reachable] lists the addresses other machines may reach it at: no
// loopback, link-local, container or bridge address, nor one of an
// interface that is down; private networks (RFC 1918) first, then CGNAT,
// then the rest. The hub's join URLs come from it.
//
// A [Resolver] finds the address this machine reaches a host from, as the
// routing table picks it (a connected UDP socket, no packet sent), and
// keeps the answer for [DefaultTTL] (30 s); each lookup is bounded by
// [DialTimeout]. On a failure it keeps its last answer. Its address is
// what {ip} in --public-url stands for.
// [Resolver.ResolveContext] may block that long on a stale answer, so a
// caller that holds a lock others wait for should use its last answer: the
// webhook dispatcher looks the address up in the background and the events
// read the last one.
//
// lib/hub, lib/host, lib/webhook and cmd/hub use it.
package netaddr
