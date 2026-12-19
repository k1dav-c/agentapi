package instanceapi

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
)

// A machine's credential: the key a hub issues a machine that joins it
// (agentapi hub join --code), which its instances and launcher sign with
// as they signed with the hub's shared secret (Sign), so it goes in the
// same webhook-secret setting. The spec is docs/specs/machine-credentials.md.

// MachineKeyPrefix starts every machine key: "amk1_" and 32 bytes in
// unpadded base64url.
const MachineKeyPrefix = "amk1_"

// The hub's routes where a machine gets its key.
const (
	// EnrollPath takes a join code ([EnrollRequest]).
	EnrollPath = "/api/machines/enroll"
	// RotatePath takes a request signed with the machine's key
	// ([RotateRequest]).
	RotatePath = "/api/machines/rotate"
	// EventMachineRotate is the event header of a rotation.
	EventMachineRotate = "machine.rotate"
)

// EnrollRequest is the body of POST /api/machines/enroll.
type EnrollRequest struct {
	// Code is a join code a signed-in user made on the hub.
	Code string `json:"code"`
	// Machine is the machine's name: its hostname, which its instance
	// IDs (<hostname>:<port>) and its launcher (host~<hostname>) carry.
	Machine string `json:"machine"`
	// PublicKey is the machine's X25519 public key for this exchange,
	// in unpadded base64url.
	PublicKey string `json:"public_key"`
}

// RotateRequest is the body of POST /api/machines/rotate, signed with the
// machine's current key.
type RotateRequest struct {
	Machine   string `json:"machine"`
	PublicKey string `json:"public_key"`
}

// EnrollResponse is the hub's answer to an enrollment or a rotation: its
// X25519 public key, from which the machine derives the key the hub
// derived ([DeriveMachineKey]), and that key's fingerprint, to check.
type EnrollResponse struct {
	Machine     string `json:"machine"`
	PublicKey   string `json:"public_key"`
	Fingerprint string `json:"fingerprint"`
}

// EncodePublicKey and DecodePublicKey write and read an X25519 public key.
func EncodePublicKey(key *ecdh.PublicKey) string {
	return base64.RawURLEncoding.EncodeToString(key.Bytes())
}

func DecodePublicKey(s string) (*ecdh.PublicKey, error) {
	data, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, errors.New("the public key isn't base64url")
	}
	key, err := ecdh.X25519().NewPublicKey(data)
	if err != nil {
		return nil, fmt.Errorf("not an X25519 public key: %w", err)
	}
	return key, nil
}

// DeriveMachineKey is the key of machine from an X25519 exchange: own is
// this side's private key, peer the other side's public key. Both sides
// get the same key, bound to the machine's name and both public keys;
// machinePub is the machine's, hubPub the hub's. The key never crosses
// the network.
func DeriveMachineKey(own *ecdh.PrivateKey, peer *ecdh.PublicKey, machine string, machinePub, hubPub *ecdh.PublicKey) (string, error) {
	shared, err := own.ECDH(peer)
	if err != nil {
		return "", err
	}
	info := "agentapi machine key v1\x00" + machine + "\x00" + string(machinePub.Bytes()) + string(hubPub.Bytes())
	key, err := hkdf.Key(sha256.New, shared, nil, info, 32)
	if err != nil {
		return "", err
	}
	return MachineKeyPrefix + base64.RawURLEncoding.EncodeToString(key), nil
}

// IsMachineKey reports whether secret is a machine key rather than a
// hub's shared secret.
func IsMachineKey(secret string) bool {
	return strings.HasPrefix(secret, MachineKeyPrefix)
}

// Fingerprint names a key or secret without giving it away: the first 8
// bytes of its SHA-256, in hex.
func Fingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

// HostInstancePrefix starts a launcher's instance ID: host~<hostname>.
const HostInstancePrefix = "host~"

// ClaimedMachine is the machine an event's instance says it is on, which a
// hub checks its signature with: its hostname, else the host of an ID
// <host>:<port> or the name of a launcher's host~<name>. A launcher whose
// hostname isn't the name in its ID is an error; "" is no machine. An
// instance may have another ID (--instance-id), so the hub also refuses an
// event for an instance it knows on another machine.
func ClaimedMachine(instance WebhookInstance) (string, error) {
	if name, ok := strings.CutPrefix(instance.ID, HostInstancePrefix); ok {
		if instance.Hostname != "" && instance.Hostname != name {
			return "", fmt.Errorf("the launcher %s names the machine %s", instance.ID, instance.Hostname)
		}
		return name, nil
	}
	if instance.Hostname != "" {
		return instance.Hostname, nil
	}
	if host, _, err := net.SplitHostPort(instance.ID); err == nil {
		return host, nil
	}
	return "", nil
}
