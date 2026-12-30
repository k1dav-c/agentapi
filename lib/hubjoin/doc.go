// Package hubjoin gets a machine its own key from its hub: [Enroll] for a
// join code, [Rotate] for a request signed with the key it has. Both sides
// derive the key from an X25519 exchange (instanceapi.DeriveMachineKey), so
// it never crosses the network, and the hub's fingerprint of it must match.
//
// cmd/hub uses it for agentapi hub join --code and rotate, and lib/httpapi
// for the hub's page giving a machine its key (POST /hub/key). They write
// the key to the config file (lib/userconfig) under the names here.
package hubjoin
