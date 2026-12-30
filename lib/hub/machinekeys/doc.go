// Package machinekeys is the hub's credentials per machine: the key each
// machine that joined with a join code signs its requests with, in place
// of the hub's shared secret. The spec is
// docs/specs/machine-credentials.md.
//
// A machine's key is the HMAC key of instanceapi.Sign, so the instances
// and the launcher sign with it as they signed with the shared secret.
// [Keys.Verify] checks a request with the key of the machine it claims
// (instanceapi.ClaimedMachine, or the body's machine): a machine with a key
// of its own is checked with it alone, a revoked one is refused, and one
// without a key may sign with the shared secret while the hub accepts it
// ([Config].RefuseShared), which the hub logs once an hour per machine and
// [Keys.List] shows for a day. [Keys.VerifyAny] tries every key, for a
// provider sync of a Tendyard that names no machine.
//
// [Keys.NewCode] makes a join code (single use, an hour), kept hashed;
// [Keys.Enroll] trades one for a key, which both sides derive from an
// X25519 exchange (instanceapi.DeriveMachineKey), so the key never crosses
// the network. A code made for no machine admits only a name without a
// key. [Keys.NewFirstKeyCode] makes one for a public key alone, which the
// hub hands to an instance of a machine on the shared secret.
// [Keys.Rotate] replaces a key for a request signed with it, once.
// [Keys.Revoke] drops a key and refuses the name.
//
// [Keys.Once] and [Keys.OnceSigned] tell a copy of a request the hub took
// (once.go): an event by its delivery ID, a launcher's token request and
// usage report and a rotation by their signature, until it stops holding.
// They are kept in the database's deliveries, written within a second and
// by [Keys.Close].
//
// The hub keeps the keys themselves, since HMAC needs them, with the join
// codes in one document of the hub's database (lib/hubdb), written at once
// on every change. Keys.mu guards them, and what was taken has a
// lock of its own; neither is held while another is taken but the
// database's. lib/hub and lib/dispatch use it; cmd/hub opens
// it on the hub's database.
package machinekeys
