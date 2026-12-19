package hub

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

	"github.com/spf13/cobra"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/userconfig"
)

// keyMachine is the config file's name of the machine its key is for.
const keyMachine = "hub-machine"

// hubBase is the hub's address without /hooks.
func hubBase(hooksURL string) string {
	return strings.TrimSuffix(strings.TrimSuffix(hooksURL, "/"), "/hooks")
}

// machineName is this machine's name on the hub: its hostname, which its
// instances' IDs and its launcher carry.
func machineName() (string, error) {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "", fmt.Errorf("this machine has no hostname to join the hub by: %v", err)
	}
	return name, nil
}

// exchange posts body to the hub's path, signed with signKey when set,
// for the machine's new key, which both sides derive from own and the
// hub's answer. It checks the hub derived the same key.
func exchange(ctx context.Context, hubURL, path, machine string, own *ecdh.PrivateKey, body any, signKey string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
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
	case resp.StatusCode == http.StatusNotFound:
		return "", fmt.Errorf("the hub at %s gives no machine keys: update it to this release, or join with --secret", hubBase(hubURL))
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

// enroll trades a join code for this machine's own key.
func enroll(ctx context.Context, hubURL, code, machine string) (string, error) {
	own, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	return exchange(ctx, hubURL, instanceapi.EnrollPath, machine, own,
		instanceapi.EnrollRequest{Code: code, Machine: machine, PublicKey: instanceapi.EncodePublicKey(own.PublicKey())}, "")
}

// rotate trades the machine's key for a new one.
func rotate(ctx context.Context, hubURL, key, machine string) (string, error) {
	own, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	return exchange(ctx, hubURL, instanceapi.RotatePath, machine, own,
		instanceapi.RotateRequest{Machine: machine, PublicKey: instanceapi.EncodePublicKey(own.PublicKey())}, key)
}

func rotateCmd() *cobra.Command {
	var opts options
	cmd := &cobra.Command{
		Use:   "rotate",
		Short: "Give this machine a new key on the hub; the old one stops working",
		Long: "Asks the hub in the config file for a new key for this machine, signed with the one it has (from " +
			"agentapi hub join --code), writes it to the config file and applies it to the AgentAPIs running now. " +
			"The launcher reads it from the config file. The old key stops working at once.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.resolve(); err != nil {
				return err
			}
			config, err := userconfig.Load(opts.configPath)
			if err != nil {
				return err
			}
			hubURL, _ := config[keyURL].(string)
			key, _ := config[keySecret].(string)
			if hubURL == "" {
				return fmt.Errorf("%s names no hub: join one first", opts.configPath)
			}
			if !instanceapi.IsMachineKey(key) {
				return errors.New("this machine joined with the hub's shared secret, not a key of its own: join it again with a join code (agentapi hub join --code)")
			}
			machine, _ := config[keyMachine].(string)
			if machine == "" {
				if machine, err = machineName(); err != nil {
					return err
				}
			}
			fresh, err := rotate(cmd.Context(), hubURL, key, machine)
			if err != nil {
				return err
			}
			config[keySecret] = fresh
			config[keyMachine] = machine
			if err := userconfig.Save(opts.configPath, config); err != nil {
				return fmt.Errorf("the hub gave this machine a new key (%s), but writing it failed, so the old one no longer works: join again with a join code made for %s: %w",
					instanceapi.Fingerprint(fresh), machine, err)
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "The hub gave %s a new key (fingerprint %s), written to %s.\n", machine, instanceapi.Fingerprint(fresh), opts.configPath)
			return applyToRunning(cmd.Context(), out, opts, webhookChange{URL: hubURL, Secret: &fresh})
		},
	}
	opts.addFlags(cmd)
	return cmd
}
