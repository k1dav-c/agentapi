package hubjoin

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/instanceapi"
)

// The config file's settings of the machine's key, as agentapi hub join
// writes them (the URL and secret are flags of agentapi server).
const (
	ConfigURL    = "webhook-url"
	ConfigSecret = "webhook-secret"
	// ConfigMachine is the machine the key is for.
	ConfigMachine = "hub-machine"
)

// Timeout is how long the hub has to answer.
const Timeout = 10 * time.Second

// hubBase is the hub's address without /hooks.
func hubBase(hooksURL string) string {
	return strings.TrimSuffix(strings.TrimSuffix(hooksURL, "/"), "/hooks")
}

// MachineName is this machine's name on the hub: its hostname, which its
// instances' IDs and its reporter carry.
func MachineName() (string, error) {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "", fmt.Errorf("this machine has no hostname to join the hub by: %v", err)
	}
	return name, nil
}

// newKeyPair makes the key pair a machine derives its key with, once.
func newKeyPair() (*ecdh.PrivateKey, error) {
	return ecdh.X25519().GenerateKey(rand.Reader)
}

// SignInPage is the error of a hub that redirects what a machine sends it.
func SignInPage(hubURL string, resp *http.Response) error {
	return fmt.Errorf("%s redirects to %s: a sign-in page is in front of it, such as a Coder port URL's. "+
		"The AgentAPIs send their events themselves, so give an address of the hub that needs no sign-in, "+
		"such as its address on your network or VPN", hubURL, resp.Header.Get("Location"))
}

// exchange posts body to the hub's path, signed with signKey when set,
// for the machine's new key, which both sides derive from own and the
// hub's answer. It checks the hub derived the same key.
func exchange(ctx context.Context, hubURL, path, machine string, own *ecdh.PrivateKey, body any, signKey string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	data, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hubBase(hubURL)+path, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if signKey != "" {
		instanceapi.SignRequest(req, signKey, data)
		req.Header.Set(instanceapi.HeaderEvent, instanceapi.EventMachineRotate)
	}
	client := &http.Client{
		Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("can't reach the hub at %s: %w", hubBase(hubURL), err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return "", SignInPage(hubURL, resp)
	case resp.StatusCode == http.StatusNotFound:
		return "", fmt.Errorf("the hub at %s gives no machine keys: update it to this release", hubBase(hubURL))
	case resp.StatusCode >= 300:
		var message struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(answer, &message) == nil && message.Message != "" {
			return "", fmt.Errorf("the hub refused: %s", message.Message)
		}
		return "", fmt.Errorf("the hub answered %s: %s", resp.Status, strings.TrimSpace(string(answer)))
	}
	var got instanceapi.EnrollResponse
	if err := json.Unmarshal(answer, &got); err != nil {
		return "", fmt.Errorf("read the hub's answer: %w", err)
	}
	if got.Machine != machine {
		return "", fmt.Errorf("the hub answered for the machine %q, not %q", got.Machine, machine)
	}
	hubPub, err := instanceapi.DecodePublicKey(got.PublicKey)
	if err != nil {
		return "", fmt.Errorf("the hub's answer: %w", err)
	}
	key, err := instanceapi.DeriveMachineKey(own, hubPub, machine, own.PublicKey(), hubPub)
	if err != nil {
		return "", err
	}
	if instanceapi.Fingerprint(key) != got.Fingerprint {
		return "", errors.New("the hub derived another key than this machine: is something between them?")
	}
	return key, nil
}

// Enroll trades a join code for machine's own key.
func Enroll(ctx context.Context, hubURL, code, machine string) (string, error) {
	own, err := newKeyPair()
	if err != nil {
		return "", err
	}
	return exchange(ctx, hubURL, instanceapi.EnrollPath, machine, own,
		instanceapi.EnrollRequest{Code: code, Machine: machine, PublicKey: instanceapi.EncodePublicKey(own.PublicKey())}, "")
}

// Rotate trades machine's key for a new one; the old one stops working.
func Rotate(ctx context.Context, hubURL, key, machine string) (string, error) {
	own, err := newKeyPair()
	if err != nil {
		return "", err
	}
	return exchange(ctx, hubURL, instanceapi.RotatePath, machine, own,
		instanceapi.RotateRequest{Machine: machine, PublicKey: instanceapi.EncodePublicKey(own.PublicKey())}, key)
}
