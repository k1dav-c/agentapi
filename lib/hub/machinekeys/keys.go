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
	// maxCodes is the most join codes waiting at once.
	maxCodes = 100
)

// Config is how the keys work.
type Config struct {
	// DB keeps the keys and join codes; nil keeps them in memory.
	DB *hubdb.DB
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
	k := &Keys{config: config, machines: map[string]*machine{}, codes: map[string]joinCode{}}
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

// Signer is who signed a request the hub took.
type Signer struct {
	Machine string
	// Key is the machine's key, which the answer is sealed with.
	Key string
}

// Error is why a request was refused.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func refused(format string, args ...any) error { return &Error{msg: fmt.Sprintf(format, args...)} }

// Verify checks that body, received with header, was signed with the key
// of the machine it claims. One the hub has no key for, or revoked, is
// refused.
func (k *Keys) Verify(claim string, header http.Header, body []byte) (Signer, error) {
	now := k.config.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	m := k.machines[claim]
	switch {
	case claim == "":
		return Signer{}, refused("the request names no machine")
	case m == nil:
		return Signer{}, refused("the machine %s has no key on the hub: join it with a join code", claim)
	case m.RevokedAt != nil:
		return Signer{}, refused("the machine %s is revoked on the hub: join it again with a join code made for it", claim)
	}
	if err := instanceapi.Verify(m.Key, header, body, now); err != nil {
		return Signer{}, refused("not signed with the key of the machine %s: %v", claim, err)
	}
	m.lastUsed = now
	return Signer{Machine: claim, Key: m.Key}, nil
}

// VerifyAny checks a request that names no machine (a provider sync of
// Tendyard 5.24 or older) with each machine's key.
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
	return Signer{}, refused("not signed with the key of a machine the hub knows: join the machine with a join code")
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
	c := joinCode{Hash: hashCode(code), Machine: machine, Expires: now.Add(CodeTTL)}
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
// it, until it joins with a code made for it.
func (k *Keys) Revoke(name string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.config.Now()
	previous := k.machines[name]
	if previous == nil {
		return ErrUnknown
	}
	if previous.RevokedAt != nil {
		return nil
	}
	k.machines[name] = &machine{Name: name, IssuedAt: previous.IssuedAt, RevokedAt: &now}
	if err := k.saveLocked(); err != nil {
		k.machines[name] = previous
		return err
	}
	k.config.Logger.Info("Revoked a machine", "machine", name)
	return nil
}

// MachineState is whether a machine signs its requests.
type MachineState string

const (
	// StateOwnKey: with a key of its own.
	StateOwnKey MachineState = "own_key"
	// StateRevoked: not at all; the hub refuses it.
	StateRevoked MachineState = "revoked"
)

// MachineStatus is a machine in GET /api/machines.
type MachineStatus struct {
	Name  string       `json:"name"`
	State MachineState `json:"state" enum:"own_key,revoked"`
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
}

// MachinesBody is GET /api/machines.
type MachinesBody struct {
	Machines []MachineStatus `json:"machines" nullable:"false"`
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
}

// HasKey reports whether name has a key now.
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
	body := MachinesBody{Machines: []MachineStatus{}}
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
	slices.SortFunc(body.Machines, func(a, b MachineStatus) int { return strings.Compare(a.Name, b.Name) })
	return body
}
