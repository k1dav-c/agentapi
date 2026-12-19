// Package hub implements agentapi hub: connecting this machine's Tendyard instances
// to a hub, the receiver that watches many. Joining writes the hub's
// webhook into the user's config file, which every agentapi server reads
// when it starts, and applies it to the Tendyard instances running now.
//
// join --code trades a join code for the machine's own key (machine.go: an
// X25519 exchange with the hub, instanceapi.DeriveMachineKey), which it
// writes as webhook-secret with hub-machine; join --secret writes the hub's
// shared secret instead. rotate replaces the key with one the hub gives
// for a request signed with it.
//
// It also holds `agentapi hub serve`, which runs lib/hub with the dispatch
// (lib/dispatch) mounted, both checking the machines' keys it opens on the
// hub's database, and snapshots its database (--backup-*); restore puts a
// snapshot back while the hub is stopped. leave removes the hub's webhook
// again; status shows what the machine is joined to, and what it signs with.
package hub
