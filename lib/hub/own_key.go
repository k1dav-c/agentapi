package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/selfupdate"
)

// The hub gives a machine that signs with the shared secret its own key
// (POST /api/machines/{name}/own-key) through an instance of it, without
// anyone running agentapi hub join there: the instance offers a public key
// it made, the hub makes a join code for that key alone, and the instance
// trades it as agentapi hub join does. Nothing that crosses the network
// lets another have the key.
//
// Whoever has the shared secret can send events in a machine's name, so an
// instance is the machine's only by its events' word: the hub gives no key
// while the instances under the name are at more than one address.

var (
	// ownKeySince is the first release whose instances offer a key pair and
	// follow the config file's key.
	ownKeySince = semver.MustParse("6.11.0")
	// launcherKeySince is the first whose launcher reads a key written to
	// the config file while it runs.
	launcherKeySince = semver.MustParse("6.1.0")
)

// ownKeyTimeout bounds all of it: the instance waits up to 10 seconds
// (hubjoin.Timeout) for the hub in it.
const ownKeyTimeout = 30 * time.Second

// olderThan reports whether version is a release before since; one that
// doesn't parse is, and a development build (0.0.0-…) isn't.
func olderThan(version string, since *semver.Version) bool {
	v, err := selfupdate.ParseVersion(version)
	if err != nil {
		return true
	}
	if v.Major() == 0 && v.Minor() == 0 && v.Patch() == 0 {
		return false
	}
	return v.LessThan(since)
}

// portPrefix is a port in a host's name, as Coder's port URLs have it
// (3284--main--dev--me.coder.example.com): one per instance.
var portPrefix = regexp.MustCompile(`^[0-9]+s?--`)

// addressOf is the host the hub reaches an instance at.
func addressOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return strings.ToLower(portPrefix.ReplaceAllString(u.Hostname(), ""))
}

// ownKeyInstances are the connected instances through which the hub can
// give the machine name its own key, by ID, or why it can't.
func (h *Hub) ownKeyInstances(name string) ([]Instance, error) {
	var connected []Instance
	var old []string
	addresses := map[string]bool{}
	for _, i := range h.store.list() {
		if i.Hostname != name || i.Connection == instanceapi.ConnectionStopped {
			continue
		}
		addresses[addressOf(i.URL)] = true
		if olderThan(i.Version, ownKeySince) {
			old = append(old, i.ID)
		}
		if i.Connection == instanceapi.ConnectionConnected {
			connected = append(connected, i)
		}
	}
	slices.Sort(old)
	switch {
	case len(connected) == 0:
		return nil, errors.New("no instance of it is connected")
	case len(addresses) > 1:
		return nil, fmt.Errorf("its instances are at %d addresses, so they may be several machines: join it with a join code", len(addresses))
	case len(old) > 0:
		return nil, fmt.Errorf("%s must run %s or later: update it first", strings.Join(old, ", "), ownKeySince)
	}
	if d := h.config.Dispatch; d != nil {
		for _, host := range d.Hosts() {
			if host.Hostname == name && !host.Stopped && olderThan(host.AgentAPIVersion, launcherKeySince) {
				return nil, fmt.Errorf("its launcher must run %s or later: run agentapi host install --now there", launcherKeySince)
			}
		}
	}
	slices.SortFunc(connected, func(a, b Instance) int { return strings.Compare(a.ID, b.ID) })
	return connected, nil
}

// giveOwnKey is POST /api/machines/{name}/own-key.
func (h *Hub) giveOwnKey(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	// A browser that goes away doesn't leave a machine halfway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), ownKeyTimeout)
	defer cancel()
	result, err := h.moveToOwnKey(ctx, name)
	if err != nil {
		h.logger.Warn("Couldn't give a machine its own key", "machine", name, "error", err)
		jsonapi.WriteError(w, err)
		return
	}
	jsonapi.Write(w, http.StatusOK, machinekeys.OwnKeyBody{Machine: name, Fingerprint: result.Fingerprint})
}

// moveToOwnKey has an instance of the machine name get it its own key. All
// of the machine's connected instances are asked for an offer first: one
// that can't take the key, or reads another config file, would be refused
// by the hub once the machine has it.
func (h *Hub) moveToOwnKey(ctx context.Context, name string) (instanceapi.HubKeyResult, error) {
	var result instanceapi.HubKeyResult
	conflict := func(format string, args ...any) error {
		return jsonapi.Errorf(http.StatusConflict, "own_key_blocked", format, args...)
	}
	instances, err := h.ownKeyInstances(name)
	if err != nil {
		return result, conflict("can't give %s its own key from here: %v", name, err)
	}
	offers := make([]instanceapi.HubKeyOffer, len(instances))
	for i, instance := range instances {
		if err := h.callInstance(ctx, instance, instanceapi.HubKeyOfferPath, nil, &offers[i]); err != nil {
			return result, conflict("%s can't take a key: %v", instance.ID, err)
		}
		if offers[i].Machine != name {
			return result, conflict("%s says it is on the machine %q, not %s", instance.ID, offers[i].Machine, name)
		}
		if offers[i].ConfigFile != offers[0].ConfigFile {
			return result, conflict("%s and %s read different config files (%s, %s), so both wouldn't get the key: join with a join code",
				instances[0].ID, instance.ID, offers[0].ConfigFile, offers[i].ConfigFile)
		}
	}
	code, err := h.machines.NewFirstKeyCode(name, offers[0].PublicKey)
	if err != nil {
		var refused *machinekeys.Error
		if errors.As(err, &refused) {
			return result, conflict("%v", err)
		}
		return result, err
	}
	if err := h.callInstance(ctx, instances[0], instanceapi.HubKeyPath, instanceapi.HubKeyRequest{Code: code}, &result); err != nil {
		if h.machines.HasKey(name) {
			return result, jsonapi.Errorf(http.StatusBadGateway, "own_key_unconfirmed", "%s has a key of its own now, but %s didn't confirm it: %v. If the machine stops reporting, join it with a join code made for it", name, instances[0].ID, err)
		}
		return result, jsonapi.Errorf(http.StatusBadGateway, "own_key_failed", "%s couldn't get the key: %v", instances[0].ID, err)
	}
	return result, nil
}

// callInstance posts body (nil is none) to path of instance's API and
// decodes its answer into out.
func (h *Hub) callInstance(ctx context.Context, instance Instance, path string, body, out any) error {
	if err := h.checkInstanceURL(instance.URL); err != nil {
		return err
	}
	var data []byte
	if body != nil {
		var err error
		if data, err = json.Marshal(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(instance.URL, "/")+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token := h.tokenFor(instance); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	err = jsonapi.Do(h.client, req, out)
	var answered *jsonapi.Error
	if errors.As(err, &answered) && answered.Message == "" {
		return fmt.Errorf("it answered %d %s", answered.Status, http.StatusText(answered.Status))
	}
	return err
}
