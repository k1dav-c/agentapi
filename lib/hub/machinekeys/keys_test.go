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
	keys, clock := newKeys(t, machinekeys.Config{Shared: "shared"})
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
	_, err = keys.Verify("dev-b", signed(t, clock, "shared", body), body)
	require.Error(t, err, "the shared secret can't sign as a machine with its own key")
	_, err = keys.Verify("dev-c", signed(t, clock, keyA, body), body)
	require.Error(t, err, "A's key can't sign as a machine without a key")

	signer, err = keys.Verify("dev-c", signed(t, clock, "shared", body), body)
	require.NoError(t, err, "a machine without a key still signs with the shared secret")
	assert.True(t, signer.Shared)

	signer, err = keys.VerifyAny(signed(t, clock, keyB, body), body)
	require.NoError(t, err)
	assert.Equal(t, "dev-b", signer.Machine)
}

func TestSharedSecretFollowsTheFlag(t *testing.T) {
	t.Parallel()
	body := []byte(`{}`)
	accepted, clock := newKeys(t, machinekeys.Config{Shared: "shared"})
	_, err := accepted.Verify("dev-a", signed(t, clock, "shared", body), body)
	require.NoError(t, err)
	assert.Equal(t, "accepted", accepted.List().SharedSecret)
	list := accepted.List().Machines
	require.Len(t, list, 1)
	assert.Equal(t, machinekeys.StateSharedSecret, list[0].State, "the list shows who still uses it")

	refused, clock := newKeys(t, machinekeys.Config{Shared: "shared", RefuseShared: true})
	_, err = refused.Verify("dev-a", signed(t, clock, "shared", body), body)
	require.Error(t, err)
	_, err = refused.VerifyAny(signed(t, clock, "shared", body), body)
	require.Error(t, err)
	assert.Equal(t, "refused", refused.List().SharedSecret)
	assert.Empty(t, refused.Shared())

	none, clock := newKeys(t, machinekeys.Config{})
	_, err = none.Verify("dev-a", signed(t, clock, "", body), body)
	require.Error(t, err)
	assert.Equal(t, "none", none.List().SharedSecret)
}

func TestRevokedMachineIsRefused(t *testing.T) {
	t.Parallel()
	keys, clock := newKeys(t, machinekeys.Config{Shared: "shared"})
	key := join(t, keys, "dev-a")
	require.NoError(t, keys.Revoke("dev-a"))
	body := []byte(`{}`)
	_, err := keys.Verify("dev-a", signed(t, clock, key, body), body)
	require.ErrorContains(t, err, "revoked")
	_, err = keys.Verify("dev-a", signed(t, clock, "shared", body), body)
	require.ErrorContains(t, err, "revoked", "nor with the shared secret")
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

	// A machine seen only with the shared secret can be revoked too.
	_, err = keys.Verify("dev-s", signed(t, clock, "shared", body), body)
	require.NoError(t, err)
	require.NoError(t, keys.Revoke("dev-s"))
	_, err = keys.Verify("dev-s", signed(t, clock, "shared", body), body)
	require.Error(t, err)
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
	keys, clock := newKeys(t, machinekeys.Config{Shared: "shared"})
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

	// Another machine's key, or the shared secret, can't rotate it.
	other := join(t, keys, "dev-b")
	clock.Advance(time.Second)
	_, err = keys.Rotate(signed(t, clock, other, body), body)
	require.Error(t, err)
	shared, _ := json.Marshal(instanceapi.RotateRequest{Machine: "dev-c", PublicKey: instanceapi.EncodePublicKey(own.PublicKey())})
	_, err = keys.Rotate(signed(t, clock, "shared", shared), shared)
	require.ErrorContains(t, err, "no key of its own")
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

// A code for a machine's first key works for its public key alone, for a
// minute, and only while the machine has no key.
func TestFirstKeyCode(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	keys, err := machinekeys.Open(machinekeys.Config{Shared: "s", Now: func() time.Time { return now }})
	require.NoError(t, err)
	pair := func() string {
		own, err := ecdh.X25519().GenerateKey(rand.Reader)
		require.NoError(t, err)
		return instanceapi.EncodePublicKey(own.PublicKey())
	}
	take := func(code, publicKey string) error {
		_, err := keys.Enroll(instanceapi.EnrollRequest{Code: code, Machine: "dev-a", PublicKey: publicKey})
		return err
	}
	mine, others := pair(), pair()
	code, err := keys.NewFirstKeyCode("dev-a", mine)
	require.NoError(t, err)
	require.ErrorContains(t, take(code, others), "another key pair")
	require.False(t, keys.HasKey("dev-a"))
	now = now.Add(time.Minute)
	require.ErrorContains(t, take(code, mine), "expired")

	first, err := keys.NewFirstKeyCode("dev-a", mine)
	require.NoError(t, err)
	second, err := keys.NewFirstKeyCode("dev-a", others)
	require.NoError(t, err)
	require.NoError(t, take(first, mine), "another's try doesn't use it up")
	require.ErrorContains(t, take(second, others), "has a key of its own already")
	_, err = keys.NewFirstKeyCode("dev-a", mine)
	require.ErrorContains(t, err, "has a key of its own already")
	require.NoError(t, keys.Revoke("dev-a"))
	_, err = keys.NewFirstKeyCode("dev-a", mine)
	require.ErrorContains(t, err, "revoked")
	_, err = keys.NewFirstKeyCode("dev-b", "nonsense")
	require.Error(t, err)
}
