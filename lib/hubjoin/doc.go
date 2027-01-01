// Package hubjoin gets a machine its own key from its hub: [Enroll] for a
// join code, [Rotate] for a request signed with the key it has. Both sides
// derive the key from an X25519 exchange (instanceapi.DeriveMachineKey), so
// it never crosses the network, and the hub's fingerprint of it must match.
//
// cmd/hub uses it for agentapi hub join --code and rotate, which
// write the key to the config file (lib/userconfig) under the names here.
// lib/httpapi reads it there.
package hubjoin
