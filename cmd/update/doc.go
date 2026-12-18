// Package update implements `agentapi update`: it installs the latest
// release in place of the program (lib/selfupdate). --check only looks,
// --restart then has the Tendyard instances running the program restart in place
// (cmd/restart), and --allow-update writes allow-update: true into the
// config file so a hub may update them from then on.
package update
