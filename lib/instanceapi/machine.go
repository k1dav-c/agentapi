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
// (agentapi hub join --code), which its instances and reporter sign with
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
	// IDs (<hostname>:<port>) and its reporter (host~<hostname>) carry.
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

// HostInstancePrefix starts a reporter's instance ID: host~<hostname>.
const HostInstancePrefix = "host~"

// ClaimedMachine is the machine an event's instance says it is on, which a
// hub checks its signature with: its hostname, else the host of an ID
// <host>:<port> or the name of a reporter's host~<name>. A reporter whose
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

// The paths of an instance's API its hub calls to give the machine its
// first key.
const (
	// HubKeyOfferPath takes no body and answers a [HubKeyOffer].
	HubKeyOfferPath = "/hub/key/offer"
	// HubKeyPath takes a [HubKeyRequest] and answers a [HubKeyResult].
	HubKeyPath = "/hub/key"
)

// HubKeyOffer is what an instance answers a hub that wants to give its
// machine a key: the public key of a pair it made for it and keeps for a
// few minutes, which the hub makes a join code for.
type HubKeyOffer struct {
	Machine   string `json:"machine" doc:"The machine's name on the hub: its hostname."`
	PublicKey string `json:"public_key" doc:"An X25519 public key made for this offer, in base64url."`
	// ConfigFile is where the machine's key goes: instances that read
	// another file wouldn't get it.
	ConfigFile string `json:"config_file" doc:"The config file the key is written to, which the machine's other AgentAPIs and its usage reporter read."`
}

// HubKeyRequest is the join code the hub made for a [HubKeyOffer].
type HubKeyRequest struct {
	Code string `json:"code" doc:"A join code the hub made for the offered public key."`
}

// HubKeyResult is the key the instance got its machine, by its
// fingerprint; the key itself is never sent.
type HubKeyResult struct {
	Machine     string `json:"machine" doc:"The machine the key is for."`
	Fingerprint string `json:"fingerprint" doc:"The key's fingerprint, as the hub shows it."`
}
