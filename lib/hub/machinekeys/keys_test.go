package machinekeys_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// signed is the header of body signed with key at the clock's time.
func signed(t *testing.T, clock quartz.Clock, key string, body []byte) http.Header {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://hub/", nil)
	require.NoError(t, err)
	instanceapi.SignRequestAt(req, key, body, clock.Now())
	return req.Header
}

// enroll joins machine with code, as agentapi hub join does, and returns
// its key.
func enroll(t *testing.T, keys *machinekeys.Keys, code, machine string) (string, error) {
	t.Helper()
	own, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)
	resp, err := keys.Enroll(instanceapi.EnrollRequest{Code: code, Machine: machine, PublicKey: instanceapi.EncodePublicKey(own.PublicKey())})
	if err != nil {
		return "", err
	}
	return derive(t, own, machine, resp), nil
}

func derive(t *testing.T, own *ecdh.PrivateKey, machine string, resp instanceapi.EnrollResponse) string {
	t.Helper()
	hubPub, err := instanceapi.DecodePublicKey(resp.PublicKey)
	require.NoError(t, err)
	key, err := instanceapi.DeriveMachineKey(own, hubPub, machine, own.PublicKey(), hubPub)
	require.NoError(t, err)
	require.Equal(t, resp.Fingerprint, instanceapi.Fingerprint(key), "both sides derive the same key")
	return key
}

func newKeys(t *testing.T, config machinekeys.Config) (*machinekeys.Keys, *quartz.Mock) {
	t.Helper()
	clock := quartz.NewMock(t)
	clock.Set(time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC))
	config.Now = func() time.Time { return clock.Now() }
	keys, err := machinekeys.Open(config)
	require.NoError(t, err)
	return keys, clock
}

func join(t *testing.T, keys *machinekeys.Keys, machine string) string {
	t.Helper()
	code, _, err := keys.NewCode("")
	require.NoError(t, err)
	key, err := enroll(t, keys, code, machine)
	require.NoError(t, err)
	return key
}

func TestMachineKeySignsOnlyAsItsMachine(t *testing.T) {
	t.Parallel()
	keys, clock := newKeys(t, machinekeys.Config{})
	keyA := join(t, keys, "dev-a")
	keyB := join(t, keys, "dev-b")
	require.NotEqual(t, keyA, keyB)
	assert.True(t, instanceapi.IsMachineKey(keyA))
	body := []byte(`{"id":"1"}`)

	signer, err := keys.Verify("dev-a", signed(t, clock, keyA, body), body)
	require.NoError(t, err)
	assert.Equal(t, machinekeys.Signer{Machine: "dev-a", Key: keyA}, signer)

	_, err = keys.Verify("dev-b", signed(t, clock, keyA, body), body)
	require.Error(t, err, "A's key can't sign as B")
	_, err = keys.Verify("dev-c", signed(t, clock, keyA, body), body)
	require.ErrorContains(t, err, "the machine dev-c has no key on the hub")
	_, err = keys.Verify("dev-c", signed(t, clock, "", body), body)
	require.Error(t, err, "unsigned")
	_, err = keys.Verify("", signed(t, clock, keyA, body), body)
	require.ErrorContains(t, err, "names no machine")

	signer, err = keys.VerifyAny(signed(t, clock, keyB, body), body)
	require.NoError(t, err)
	assert.Equal(t, "dev-b", signer.Machine)
	_, err = keys.VerifyAny(signed(t, clock, "another", body), body)
	require.Error(t, err)
}

func TestRevokedMachineIsRefused(t *testing.T) {
	t.Parallel()
	keys, clock := newKeys(t, machinekeys.Config{})
	key := join(t, keys, "dev-a")
	require.NoError(t, keys.Revoke("dev-a"))
	body := []byte(`{}`)
	_, err := keys.Verify("dev-a", signed(t, clock, key, body), body)
	require.ErrorContains(t, err, "revoked")
	_, err = keys.VerifyAny(signed(t, clock, key, body), body)
	require.Error(t, err)

	// A code for anyone doesn't admit it again; one made for it does.
	code, _, err := keys.NewCode("")
	require.NoError(t, err)
	_, err = enroll(t, keys, code, "dev-a")
	require.Error(t, err)
	code, _, err = keys.NewCode("dev-a")
	require.NoError(t, err)
	again, err := enroll(t, keys, code, "dev-a")
	require.NoError(t, err)
	_, err = keys.Verify("dev-a", signed(t, clock, again, body), body)
	require.NoError(t, err)

	require.ErrorIs(t, keys.Revoke("never-seen"), machinekeys.ErrUnknown)
}

func TestJoinCodes(t *testing.T) {
	t.Parallel()
	keys, clock := newKeys(t, machinekeys.Config{})
	code, expires, err := keys.NewCode("")
	require.NoError(t, err)
	assert.Equal(t, clock.Now().Add(machinekeys.CodeTTL), expires)
	_, err = enroll(t, keys, code, "dev-a")
	require.NoError(t, err)
	_, err = enroll(t, keys, code, "dev-b")
	require.Error(t, err, "a code works once")

	code, _, err = keys.NewCode("dev-b")
	require.NoError(t, err)
	_, err = enroll(t, keys, code, "dev-c")
	require.ErrorContains(t, err, "for the machine dev-b")

	code, _, err = keys.NewCode("")
	require.NoError(t, err)
	_, err = enroll(t, keys, code, "dev-a")
	require.ErrorContains(t, err, "has a key", "a code for anyone can't take over a machine with a key")

	code, _, err = keys.NewCode("")
	require.NoError(t, err)
	clock.Advance(machinekeys.CodeTTL)
	_, err = enroll(t, keys, code, "dev-d")
	require.Error(t, err, "an expired code")

	_, _, err = keys.NewCode("not a name")
	require.Error(t, err)
}

func TestRotate(t *testing.T) {
	t.Parallel()
	keys, clock := newKeys(t, machinekeys.Config{})
	old := join(t, keys, "dev-a")
	own, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)
	body, err := json.Marshal(instanceapi.RotateRequest{Machine: "dev-a", PublicKey: instanceapi.EncodePublicKey(own.PublicKey())})
	require.NoError(t, err)
	header := signed(t, clock, old, body)
	resp, err := keys.Rotate(header, body)
	require.NoError(t, err)
	fresh := derive(t, own, "dev-a", resp)

	_, err = keys.Rotate(header, body)
	require.Error(t, err, "a copy is refused")
	probe := []byte(`{}`)
	_, err = keys.Verify("dev-a", signed(t, clock, old, probe), probe)
	require.Error(t, err, "the old key stops at once")
	_, err = keys.Verify("dev-a", signed(t, clock, fresh, probe), probe)
	require.NoError(t, err)

	// Another machine's key can't rotate it.
	other := join(t, keys, "dev-b")
	clock.Advance(time.Second)
	_, err = keys.Rotate(signed(t, clock, other, body), body)
	require.Error(t, err)
}

func TestKeysOutliveARestart(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := hubdb.Open(path, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	keys, clock := newKeys(t, machinekeys.Config{DB: db})
	key := join(t, keys, "dev-a")
	code, _, err := keys.NewCode("dev-b")
	require.NoError(t, err)
	require.NoError(t, keys.Revoke("dev-a"))
	require.NoError(t, keys.Revoke("dev-a"), "twice is fine")
	key2 := join(t, keys, "dev-x")
	require.NoError(t, db.Close())

	db, err = hubdb.Open(path, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	reopened, err := machinekeys.Open(machinekeys.Config{DB: db, Now: func() time.Time { return clock.Now() }})
	require.NoError(t, err)
	body := []byte(`{}`)
	_, err = reopened.Verify("dev-a", signed(t, clock, key, body), body)
	require.ErrorContains(t, err, "revoked")
	_, err = reopened.Verify("dev-x", signed(t, clock, key2, body), body)
	require.NoError(t, err)
	_, err = enroll(t, reopened, code, "dev-b")
	require.NoError(t, err, "the code was kept")

	list := reopened.List().Machines
	require.Len(t, list, 3)
	assert.Equal(t, machinekeys.StateRevoked, list[0].State)
	assert.Empty(t, list[0].Fingerprint)
	assert.Equal(t, instanceapi.Fingerprint(key2), list[2].Fingerprint)
}
