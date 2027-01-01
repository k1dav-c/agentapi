package machinekeys

import (
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// The document the keys are kept in.
const (
	docName    = "machine_keys"
	docVersion = 1
)

// Timings.
const (
	// CodeTTL is how long a join code works.
	CodeTTL = time.Hour
	// firstKeyTTL is how long a code for a machine's first key works: the
	// hub hands it straight to the machine.
	firstKeyTTL = time.Minute
	// sharedSeen is how long the list shows a machine that signed with the
	// shared secret.
	sharedSeen = 24 * time.Hour
	// sharedWarnEvery is how often the log says a machine still uses the
	// shared secret.
	sharedWarnEvery = time.Hour
	// maxCodes is the most join codes waiting at once.
	maxCodes = 100
)

// Config is how the keys work.
type Config struct {
	// DB keeps the keys and join codes; nil keeps them in memory.
	DB *hubdb.DB
	// Shared is the hub's shared secret (--secret), which machines without
	// a key of their own may sign with unless RefuseShared; empty is none.
	Shared       string
	RefuseShared bool
	// Now is the time; nil is time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// Keys are the machines' keys and the join codes.
type Keys struct {
	config Config

	mu       sync.Mutex
	machines map[string]*machine
	codes    map[string]joinCode
	// sharedUse is when each machine last signed with the shared secret,
	// and sharedWarned when the log last said so.
	sharedUse    map[string]time.Time
	sharedWarned map[string]time.Time
	// taken is what the hub took once (Once); it has a lock of its own.
	taken *taken
}

// machine is a machine's credential as the hub keeps it.
type machine struct {
	Name string `json:"name"`
	// Key is its key; empty once revoked.
	Key       string     `json:"key,omitempty"`
	IssuedAt  time.Time  `json:"issued_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	// lastUsed is when it last signed a request the hub took.
	lastUsed time.Time
}

// joinCode is a join code, by its hash.
type joinCode struct {
	Hash    string    `json:"hash"`
	Machine string    `json:"machine,omitempty"`
	Expires time.Time `json:"expires"`
	// PublicKey, if set, is the only public key it is traded for, and only
	// while Machine has no key (NewFirstKeyCode).
	PublicKey string `json:"public_key,omitempty"`
}

type document struct {
	Machines []*machine `json:"machines"`
	Codes    []joinCode `json:"codes"`
}

// Open returns the keys config.DB keeps.
func Open(config Config) (*Keys, error) {
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Logger == nil {
		config.Logger = slog.New(slog.DiscardHandler)
	}
	k := &Keys{
		config: config, machines: map[string]*machine{}, codes: map[string]joinCode{},
		sharedUse: map[string]time.Time{}, sharedWarned: map[string]time.Time{},
	}
	var err error
	if k.taken, err = newTaken(config.DB, config.Now); err != nil {
		return nil, err
	}
	var doc document
	if _, err := hubdb.LoadDocument(config.DB, docName, docVersion, &doc, false); err != nil {
		return nil, err
	}
	for _, m := range doc.Machines {
		k.machines[m.Name] = m
	}
	for _, c := range doc.Codes {
		k.codes[c.Hash] = c
	}
	return k, nil
}

// saveLocked keeps the keys and codes at once.
func (k *Keys) saveLocked() error {
	doc := document{Machines: make([]*machine, 0, len(k.machines)), Codes: make([]joinCode, 0, len(k.codes))}
	for _, m := range k.machines {
		doc.Machines = append(doc.Machines, m)
	}
	now := k.config.Now()
	for hash, c := range k.codes {
		if !now.Before(c.Expires) {
			delete(k.codes, hash)
			continue
		}
		doc.Codes = append(doc.Codes, c)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return hubdb.SaveDocument(k.config.DB, docName, docVersion, data)
}

// SharedAccepted reports whether machines without a key of their own may
// sign with the shared secret.
func (k *Keys) SharedAccepted() bool {
	return k.config.Shared != "" && !k.config.RefuseShared
}

// Shared is the shared secret while the hub accepts it, else "".
func (k *Keys) Shared() string {
	if !k.SharedAccepted() {
		return ""
	}
	return k.config.Shared
}

// Signer is who signed a request the hub took.
type Signer struct {
	// Machine is the machine it claimed; "" for none.
	Machine string
	// Shared is set when it signed with the shared secret.
	Shared bool
	// Key is what it signed with, which the answer is sealed with.
	Key string
}

// Error is why a request was refused.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func refused(format string, args ...any) error { return &Error{msg: fmt.Sprintf(format, args...)} }

// Verify checks that body, received with header, was signed by the machine
// it claims: with its own key when it has one, never when it is revoked,
// else with the shared secret while the hub accepts it.
func (k *Keys) Verify(claim string, header http.Header, body []byte) (Signer, error) {
	now := k.config.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	if m := k.machines[claim]; m != nil && claim != "" {
		if m.RevokedAt != nil {
			return Signer{}, refused("the machine %s is revoked on the hub: join it again with a join code made for it", claim)
		}
		if err := instanceapi.Verify(m.Key, header, body, now); err != nil {
			return Signer{}, refused("not signed with the key of the machine %s: %v", claim, err)
		}
		m.lastUsed = now
		return Signer{Machine: claim, Key: m.Key}, nil
	}
	return k.verifySharedLocked(claim, header, body, now)
}

// VerifyAny checks a request that names no machine (a provider sync of
// Tendyard 5.24 or older): with each machine's key, then the shared
// secret.
func (k *Keys) VerifyAny(header http.Header, body []byte) (Signer, error) {
	now := k.config.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, m := range k.machines {
		if m.RevokedAt == nil && instanceapi.Verify(m.Key, header, body, now) == nil {
			m.lastUsed = now
			return Signer{Machine: m.Name, Key: m.Key}, nil
		}
	}
	return k.verifySharedLocked("", header, body, now)
}

func (k *Keys) verifySharedLocked(claim string, header http.Header, body []byte, now time.Time) (Signer, error) {
	if !k.SharedAccepted() {
		if claim == "" {
			return Signer{}, refused("the hub takes only requests signed with a machine's own key: join the machine with a join code")
		}
		return Signer{}, refused("the machine %s has no key of its own on the hub, which refuses its shared secret: join it with a join code", claim)
	}
	if err := instanceapi.Verify(k.config.Shared, header, body, now); err != nil {
		return Signer{}, refused("invalid signature: %v", err)
	}
	name := claim
	if name == "" {
		name = "(unnamed)"
	}
	k.sharedUse[name] = now
	if last, ok := k.sharedWarned[name]; !ok || now.Sub(last) >= sharedWarnEvery {
		k.sharedWarned[name] = now
		k.config.Logger.Warn("A machine signs with the hub's shared secret: join it again with a join code so it gets a key of its own (Hub settings → Machines)", "machine", name)
	}
	return Signer{Machine: claim, Shared: true, Key: k.config.Shared}, nil
}

// hashCode is a join code as the hub keeps it.
func hashCode(code string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

// ValidName reports whether name can be a machine's: a hostname.
func ValidName(name string) bool {
	if name == "" || len(name) > 253 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_') {
			return false
		}
	}
	return true
}

// NewCode makes a join code, for machine alone when it is set. It works
// once, for CodeTTL.
func (k *Keys) NewCode(machine string) (string, time.Time, error) {
	if machine != "" && !ValidName(machine) {
		return "", time.Time{}, refused("%q isn't a machine's name", machine)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.newCodeLocked(joinCode{Machine: machine}, CodeTTL)
}

// NewFirstKeyCode makes a join code that gives machine its first key, for
// publicKey alone: whoever else reads it on its way can't use it. It is
// refused for a machine that has a key or is revoked, as is the code once
// the machine got one meanwhile.
func (k *Keys) NewFirstKeyCode(machine, publicKey string) (string, error) {
	if !ValidName(machine) {
		return "", refused("%q isn't a machine's name", machine)
	}
	if _, err := instanceapi.DecodePublicKey(publicKey); err != nil {
		return "", refused("%v", err)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.keylessLocked(machine); err != nil {
		return "", err
	}
	code, _, err := k.newCodeLocked(joinCode{Machine: machine, PublicKey: publicKey}, firstKeyTTL)
	return code, err
}

// keylessLocked refuses a machine that has a key, or had one.
func (k *Keys) keylessLocked(machine string) error {
	m := k.machines[machine]
	switch {
	case m == nil:
		return nil
	case m.RevokedAt != nil:
		return refused("the machine %s is revoked: join it again with a join code made for it", machine)
	default:
		return refused("the machine %s has a key of its own already", machine)
	}
}

// newCodeLocked keeps c, for ttl, and returns its code.
func (k *Keys) newCodeLocked(c joinCode, ttl time.Duration) (string, time.Time, error) {
	code := "ajc1_" + rand.Text()
	now := k.config.Now()
	for hash, c := range k.codes {
		if !now.Before(c.Expires) {
			delete(k.codes, hash)
		}
	}
	if len(k.codes) >= maxCodes {
		return "", time.Time{}, refused("%d join codes wait to be used: use or let some expire first", maxCodes)
	}
	c.Hash, c.Expires = hashCode(code), now.Add(ttl)
	k.codes[c.Hash] = c
	if err := k.saveLocked(); err != nil {
		delete(k.codes, c.Hash)
		return "", time.Time{}, err
	}
	return code, c.Expires, nil
}

// issueLocked derives machine's new key from its public key and keeps it.
func (k *Keys) issueLocked(name, publicKey string) (instanceapi.EnrollResponse, error) {
	machinePub, err := instanceapi.DecodePublicKey(publicKey)
	if err != nil {
		return instanceapi.EnrollResponse{}, refused("%v", err)
	}
	own, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return instanceapi.EnrollResponse{}, err
	}
	key, err := instanceapi.DeriveMachineKey(own, machinePub, name, machinePub, own.PublicKey())
	if err != nil {
		return instanceapi.EnrollResponse{}, refused("%v", err)
	}
	previous := k.machines[name]
	k.machines[name] = &machine{Name: name, Key: key, IssuedAt: k.config.Now()}
	if err := k.saveLocked(); err != nil {
		if previous != nil {
			k.machines[name] = previous
		} else {
			delete(k.machines, name)
		}
		return instanceapi.EnrollResponse{}, err
	}
	delete(k.sharedUse, name)
	return instanceapi.EnrollResponse{Machine: name, PublicKey: instanceapi.EncodePublicKey(own.PublicKey()), Fingerprint: instanceapi.Fingerprint(key)}, nil
}

// Enroll gives the machine req names a key for a join code. A code made
// for no machine admits only a name without a key; replacing a machine's
// key, or admitting a revoked one, takes a code made for it.
func (k *Keys) Enroll(req instanceapi.EnrollRequest) (instanceapi.EnrollResponse, error) {
	if !ValidName(req.Machine) {
		return instanceapi.EnrollResponse{}, refused("%q isn't a machine's name", req.Machine)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	hash := hashCode(req.Code)
	c, ok := k.codes[hash]
	if !ok || !k.config.Now().Before(c.Expires) {
		return instanceapi.EnrollResponse{}, refused("the join code is unknown, used or expired: make a new one on the hub's page")
	}
	if c.Machine != "" && c.Machine != req.Machine {
		return instanceapi.EnrollResponse{}, refused("the join code is for the machine %s, not %s", c.Machine, req.Machine)
	}
	if c.Machine == "" && k.machines[req.Machine] != nil {
		return instanceapi.EnrollResponse{}, refused("the machine %s has a key on the hub already, or was revoked: use a join code made for it (Hub settings → Machines), or agentapi hub rotate", req.Machine)
	}
	if c.PublicKey != "" {
		if c.PublicKey != req.PublicKey {
			return instanceapi.EnrollResponse{}, refused("the join code is for another key pair of the machine %s", c.Machine)
		}
		if err := k.keylessLocked(c.Machine); err != nil {
			return instanceapi.EnrollResponse{}, err
		}
	}
	delete(k.codes, hash)
	resp, err := k.issueLocked(req.Machine, req.PublicKey)
	if err != nil {
		k.codes[hash] = c
		return instanceapi.EnrollResponse{}, err
	}
	k.config.Logger.Info("A machine joined the hub with its own key", "machine", req.Machine, "fingerprint", resp.Fingerprint)
	return resp, nil
}

// Rotate gives a machine a new key, for a request signed with its
// current one; the old one stops working at once. A copy of the request
// is refused.
func (k *Keys) Rotate(header http.Header, body []byte) (instanceapi.EnrollResponse, error) {
	var req instanceapi.RotateRequest
	if err := json.Unmarshal(body, &req); err != nil || req.Machine == "" {
		return instanceapi.EnrollResponse{}, refused(`send {"machine": ..., "public_key": ...}`)
	}
	signer, err := k.Verify(req.Machine, header, body)
	if err != nil {
		return instanceapi.EnrollResponse{}, err
	}
	if signer.Shared {
		return instanceapi.EnrollResponse{}, refused("the machine %s has no key of its own to rotate: join it with a join code", req.Machine)
	}
	if !k.OnceSigned(header) {
		return instanceapi.EnrollResponse{}, refused("the rotation was answered already")
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if m := k.machines[req.Machine]; m == nil || !hmac.Equal([]byte(m.Key), []byte(signer.Key)) {
		// Revoked or rotated since it was checked.
		return instanceapi.EnrollResponse{}, refused("the machine %s's key changed meanwhile", req.Machine)
	}
	resp, err := k.issueLocked(req.Machine, req.PublicKey)
	if err == nil {
		k.config.Logger.Info("A machine rotated its key", "machine", req.Machine, "fingerprint", resp.Fingerprint)
	}
	return resp, err
}

// ErrUnknown is a machine the hub has no key for.
var ErrUnknown = errors.New("no such machine")

// Revoke drops name's key: the hub then refuses every request that claims
// it, signed with the old key or the shared secret alike, until it joins
// with a code made for it.
func (k *Keys) Revoke(name string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.config.Now()
	previous := k.machines[name]
	if previous == nil && k.sharedUse[name].IsZero() {
		return ErrUnknown
	}
	if previous != nil && previous.RevokedAt != nil {
		return nil
	}
	m := &machine{Name: name, RevokedAt: &now}
	if previous != nil {
		m.IssuedAt = previous.IssuedAt
	}
	k.machines[name] = m
	if err := k.saveLocked(); err != nil {
		if previous != nil {
			k.machines[name] = previous
		} else {
			delete(k.machines, name)
		}
		return err
	}
	delete(k.sharedUse, name)
	k.config.Logger.Info("Revoked a machine", "machine", name)
	return nil
}

// MachineState is how a machine signs its requests.
type MachineState string

const (
	// StateOwnKey: with a key of its own.
	StateOwnKey MachineState = "own_key"
	// StateSharedSecret: with the hub's shared secret, in the last 24
	// hours.
	StateSharedSecret MachineState = "shared_secret"
	// StateRevoked: not at all; the hub refuses it.
	StateRevoked MachineState = "revoked"
)

// MachineStatus is a machine in GET /api/machines.
type MachineStatus struct {
	Name  string       `json:"name"`
	State MachineState `json:"state" enum:"own_key,shared_secret,revoked"`
	// Fingerprint names its key (the first 8 bytes of its SHA-256); the
	// hub never returns a key.
	Fingerprint string     `json:"fingerprint,omitempty"`
	IssuedAt    *time.Time `json:"issued_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	// LastUsed is when it last signed a request the hub took, since the
	// hub started.
	LastUsed *time.Time `json:"last_used,omitempty"`
	// UsageReportedAt is when its reporter last reported the machine's
	// usage (lib/hub/usage); lib/hub fills it in.
	UsageReportedAt *time.Time `json:"usage_reported_at,omitempty"`
	// CanGetKey is whether the hub can give the machine, on the shared
	// secret, its own key now (POST /api/machines/{name}/own-key), and
	// OwnKeyBlocked why it can't; lib/hub fills them in.
	CanGetKey     bool   `json:"can_get_key,omitempty"`
	OwnKeyBlocked string `json:"own_key_blocked,omitempty"`
}

// OwnKeyBody is POST /api/machines/{name}/own-key: the key the machine got.
type OwnKeyBody struct {
	Machine     string `json:"machine"`
	Fingerprint string `json:"fingerprint"`
}

// MachinesBody is GET /api/machines.
type MachinesBody struct {
	Machines []MachineStatus `json:"machines" nullable:"false"`
	// SharedSecret says whether the hub takes its shared secret from
	// machines without a key of their own: "accepted", "refused" (by
	// --refuse-shared-secret) or "none" (no --secret).
	SharedSecret string `json:"shared_secret" enum:"accepted,refused,none"`
}

// JoinCodeRequest is POST /api/machines/join-codes.
type JoinCodeRequest struct {
	// Machine, if set, is the only machine the code admits; it may then
	// replace that machine's key, or admit it again once revoked.
	Machine string `json:"machine,omitempty"`
}

// JoinCodeBody is the code POST /api/machines/join-codes made.
type JoinCodeBody struct {
	Code      string    `json:"code"`
	Machine   string    `json:"machine,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

// WireTypes are the bodies of the machines' routes, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[MachinesBody](),
	reflect.TypeFor[JoinCodeRequest](),
	reflect.TypeFor[JoinCodeBody](),
	reflect.TypeFor[OwnKeyBody](),
}

// HasKey reports whether name signs with a key of its own now.
func (k *Keys) HasKey(name string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	m, ok := k.machines[name]
	return ok && m.RevokedAt == nil
}

// List is GET /api/machines: by name.
func (k *Keys) List() MachinesBody {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.config.Now()
	body := MachinesBody{Machines: []MachineStatus{}, SharedSecret: "accepted"}
	switch {
	case k.config.Shared == "":
		body.SharedSecret = "none"
	case k.config.RefuseShared:
		body.SharedSecret = "refused"
	}
	ptr := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	for _, m := range k.machines {
		status := MachineStatus{Name: m.Name, State: StateOwnKey, IssuedAt: ptr(m.IssuedAt), LastUsed: ptr(m.lastUsed)}
		if m.RevokedAt != nil {
			status.State, status.RevokedAt = StateRevoked, m.RevokedAt
		} else {
			status.Fingerprint = instanceapi.Fingerprint(m.Key)
		}
		body.Machines = append(body.Machines, status)
	}
	for name, at := range k.sharedUse {
		if now.Sub(at) > sharedSeen {
			delete(k.sharedUse, name)
			continue
		}
		body.Machines = append(body.Machines, MachineStatus{Name: name, State: StateSharedSecret, LastUsed: ptr(at)})
	}
	slices.SortFunc(body.Machines, func(a, b MachineStatus) int { return strings.Compare(a.Name, b.Name) })
	return body
}
