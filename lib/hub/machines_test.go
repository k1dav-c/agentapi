package hub_test

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/provider"
)

// joinMachine makes a join code for machine (empty: for any) as a
// signed-in user, and trades it for the machine's key as agentapi hub
// join --code does.
func joinMachine(t *testing.T, hubURL, codeFor, machine string) (string, int) {
	t.Helper()
	var made machinekeys.JoinCodeBody
	require.Equal(t, http.StatusCreated, request(t, http.MethodPost, hubURL+"/api/machines/join-codes", hubToken, machinekeys.JoinCodeRequest{Machine: codeFor}, &made))
	return enrollWith(t, hubURL, made.Code, machine)
}

func enrollWith(t *testing.T, hubURL, code, machine string) (string, int) {
	t.Helper()
	own, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)
	var resp instanceapi.EnrollResponse
	status := request(t, http.MethodPost, hubURL+instanceapi.EnrollPath, "",
		instanceapi.EnrollRequest{Code: code, Machine: machine, PublicKey: instanceapi.EncodePublicKey(own.PublicKey())}, &resp)
	if status != http.StatusOK {
		return "", status
	}
	hubPub, err := instanceapi.DecodePublicKey(resp.PublicKey)
	require.NoError(t, err)
	key, err := instanceapi.DeriveMachineKey(own, hubPub, machine, own.PublicKey(), hubPub)
	require.NoError(t, err)
	require.Equal(t, resp.Fingerprint, instanceapi.Fingerprint(key))
	return key, status
}

// machineEvent is an instance.started of the instance id on machine.
func machineEvent(delivery, id, machine string) map[string]any {
	return map[string]any{
		"id": delivery, "type": "instance.started", "created_at": time.Now(),
		"instance": map[string]any{"id": id, "hostname": machine, "server_id": "s-" + delivery, "url": "http://127.0.0.1:1", "agent_type": "claude"},
	}
}

func listMachines(t *testing.T, hubURL string) machinekeys.MachinesBody {
	t.Helper()
	var body machinekeys.MachinesBody
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/machines", hubToken, nil, &body))
	return body
}

// A machine's key signs only that machine's events; the shared secret
// signs only for machines without a key, and nothing signs for a revoked
// one.
func TestHubMachineKeys(t *testing.T) {
	hubURL := startHubWith(t, following(""), false).URL
	keyA, status := joinMachine(t, hubURL, "", "dev-a")
	require.Equal(t, http.StatusOK, status)
	keyB, _ := joinMachine(t, hubURL, "", "dev-b")

	assert.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent("a1", "dev-a:3284", "dev-a"), keyA, time.Now()))
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubURL, machineEvent("a2", "dev-b:3284", "dev-b"), keyA, time.Now()), "A's key can't sign as B")
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubURL, machineEvent("a3", "dev-b:3284", "dev-b"), hubSecret, time.Now()), "nor can the shared secret, once B has a key")
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent("b1", "dev-b:3284", "dev-b"), keyB, time.Now()))
	// An instance stays on its machine, whatever ID another one names.
	assert.Equal(t, http.StatusForbidden, postEvent(t, hubURL, machineEvent("a4", "dev-b:3284", "dev-a"), keyA, time.Now()))
	// A launcher's event that describes another machine.
	launcher := map[string]any{
		"id": "h1", "type": "host.heartbeat", "created_at": time.Now(),
		"instance": map[string]any{"id": "host~dev-a", "hostname": "dev-a", "server_id": "r1"},
		"data":     map[string]any{"hostname": "dev-b", "url": "http://10.0.0.2:3291", "token": "t"},
	}
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubURL, launcher, keyB, time.Now()))
	assert.Equal(t, http.StatusBadRequest, postEvent(t, hubURL, launcher, keyA, time.Now()))

	// A machine without a key still signs with the shared secret, and
	// the list says so.
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent("c1", "dev-c:3284", "dev-c"), hubSecret, time.Now()))
	list := listMachines(t, hubURL)
	assert.Equal(t, "accepted", list.SharedSecret)
	require.Len(t, list.Machines, 3)
	assert.Equal(t, machinekeys.StateOwnKey, list.Machines[0].State)
	assert.Equal(t, instanceapi.Fingerprint(keyA), list.Machines[0].Fingerprint)
	assert.NotNil(t, list.Machines[0].LastUsed)
	assert.Equal(t, machinekeys.StateSharedSecret, list.Machines[2].State)

	// A code for any machine can't take over one with a key.
	_, status = joinMachine(t, hubURL, "", "dev-a")
	assert.Equal(t, http.StatusUnauthorized, status)

	// Revoked: refused with its key, and with the shared secret.
	require.Equal(t, http.StatusNoContent, request(t, http.MethodPost, hubURL+"/api/machines/dev-a/revoke", hubToken, nil, nil))
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubURL, machineEvent("a5", "dev-a:3284", "dev-a"), keyA, time.Now()))
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubURL, machineEvent("a6", "dev-a:3285", "dev-a"), hubSecret, time.Now()))
	assert.Equal(t, http.StatusNotFound, request(t, http.MethodPost, hubURL+"/api/machines/nowhere/revoke", hubToken, nil, nil))
	assert.Equal(t, machinekeys.StateRevoked, listMachines(t, hubURL).Machines[0].State)

	// Admitted again by a code made for it.
	keyA2, status := joinMachine(t, hubURL, "dev-a", "dev-a")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent("a7", "dev-a:3284", "dev-a"), keyA2, time.Now()))

	// Only a signed-in user makes codes and sees the machines.
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodPost, hubURL+"/api/machines/join-codes", "", nil, nil))
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodGet, hubURL+"/api/machines", "", nil, nil))
	assert.Equal(t, http.StatusUnauthorized, request(t, http.MethodPost, hubURL+"/api/machines/dev-b/revoke", "", nil, nil))
}

// With --refuse-shared-secret, only machines' own keys sign.
func TestHubRefusesTheSharedSecret(t *testing.T) {
	config := following("")
	config.RefuseSharedSecret = true
	hubURL := startHubWith(t, config, false).URL
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubURL, machineEvent("c1", "dev-c:3284", "dev-c"), hubSecret, time.Now()))
	key, _ := joinMachine(t, hubURL, "", "dev-c")
	assert.Equal(t, http.StatusNoContent, postEvent(t, hubURL, machineEvent("c2", "dev-c:3284", "dev-c"), key, time.Now()))
	assert.Equal(t, "refused", listMachines(t, hubURL).SharedSecret)

	var join struct {
		Secret string `json:"secret"`
	}
	require.Equal(t, http.StatusOK, request(t, http.MethodGet, hubURL+"/api/join", hubToken, nil, &join))
	assert.Empty(t, join.Secret, "the page never shows a secret the hub refuses")
}

// syncAs posts a provider sync signed with key, naming machine, and
// returns the status and the answer.
func syncAs(t *testing.T, hubURL, key, machine string) (int, provider.SyncResponse) {
	t.Helper()
	body, err := json.Marshal(provider.SyncRequest{Nonce: "n-" + machine, Machine: machine})
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, hubURL+provider.SyncPath, bytes.NewReader(body))
	require.NoError(t, err)
	instanceapi.SignRequest(req, key, body)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	var answer provider.SyncResponse
	_ = json.Unmarshal(data, &answer)
	return resp.StatusCode, answer
}

// The providers' sync is sealed with the key of the machine that asks.
func TestHubProvidersSealedPerMachine(t *testing.T) {
	hubURL := startHubWith(t, hub.Config{}, false).URL
	code, _ := putProviders(t, hubURL, []map[string]any{{"id": "kimi", "base_url": "https://gw.example.com/v1", "api_key": "sk-1"}})
	require.Equal(t, http.StatusOK, code)
	keyA, _ := joinMachine(t, hubURL, "", "dev-a")
	keyB, _ := joinMachine(t, hubURL, "", "dev-b")

	status, answer := syncAs(t, hubURL, keyA, "dev-a")
	require.Equal(t, http.StatusOK, status)
	_, err := provider.Open(keyB, answer.Sealed)
	require.Error(t, err, "B's key doesn't open A's answer")
	_, err = provider.Open(hubSecret, answer.Sealed)
	require.Error(t, err, "nor does the shared secret")
	opened, err := provider.Open(keyA, answer.Sealed)
	require.NoError(t, err)
	assert.Equal(t, "sk-1", opened[0].APIKey)

	status, _ = syncAs(t, hubURL, keyA, "dev-b")
	assert.Equal(t, http.StatusUnauthorized, status, "A's key can't ask as B")
	status, answer = syncAs(t, hubURL, keyB, "")
	require.Equal(t, http.StatusOK, status, "one that names no machine (5.24 and older) is checked with every key")
	_, err = provider.Open(keyB, answer.Sealed)
	require.NoError(t, err)

	// HubSync, as an instance runs it: it names this machine, whose key
	// alone signs for it.
	hostname, err := os.Hostname()
	require.NoError(t, err)
	key := keyA
	source := provider.NewSource("", nil)
	sync := &provider.HubSync{Source: source, Hub: func() (string, string) { return hubURL + "/hooks", key }}
	assert.ErrorContains(t, sync.Sync(context.Background()), "401", "A's key doesn't sign for this machine")
	key, _ = joinMachine(t, hubURL, "", hostname)
	require.NoError(t, sync.Sync(context.Background()))
	kimi, ok := source.Lookup("kimi")
	require.True(t, ok)
	assert.Equal(t, "sk-1", kimi.APIKey)
}

// A key is rotated with a request signed with it, once.
func TestHubRotatesAMachineKey(t *testing.T) {
	hubURL := startHubWith(t, hub.Config{}, false).URL
	old, _ := joinMachine(t, hubURL, "", "dev-a")
	own, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)
	body, err := json.Marshal(instanceapi.RotateRequest{Machine: "dev-a", PublicKey: instanceapi.EncodePublicKey(own.PublicKey())})
	require.NoError(t, err)
	post := func(key string) int {
		req, err := http.NewRequest(http.MethodPost, hubURL+instanceapi.RotatePath, bytes.NewReader(body))
		require.NoError(t, err)
		instanceapi.SignRequest(req, key, body)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	assert.Equal(t, http.StatusUnauthorized, post(hubSecret))
	assert.Equal(t, http.StatusOK, post(old))
	assert.Equal(t, http.StatusUnauthorized, post(old), "the old key no longer works")
	assert.Equal(t, http.StatusUnauthorized, postEvent(t, hubURL, machineEvent("a1", "dev-a:3284", "dev-a"), old, time.Now()))
}
