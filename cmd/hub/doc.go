// Package hub implements agentapi hub: connecting this machine's Tendyard instances
// to a hub, the receiver that watches many. Joining writes the hub's
// webhook into the user's config file, which every agentapi server reads
// when it starts, and applies it to the Tendyard instances running now.
//
// It also holds `agentapi hub serve`, which runs lib/hub with the dispatch
// (lib/dispatch) mounted, and snapshots its database (--backup-*);
// restore puts a snapshot back while the hub is stopped. leave removes the
// hub's webhook again; status shows what the machine is joined to.
package hub
