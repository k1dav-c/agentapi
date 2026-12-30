package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/coder/agentapi/lib/hubjoin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/netaddr"
	"github.com/coder/agentapi/lib/registry"
	"github.com/coder/agentapi/lib/selfupdate"
	"github.com/coder/agentapi/lib/userconfig"
)

// The config file's settings the hub uses: the server flags of the same
// name.
const (
	keyURL    = hubjoin.ConfigURL
	keySecret = hubjoin.ConfigSecret
	keyEvents = "webhook-events"
	keyPublic = "public-url"
	// keyAllowUpdate lets the hub update the AgentAPIs through their API.
	keyAllowUpdate = "allow-update"
)

// defaultEvents are the events a hub gets: the instances starting, their
// heartbeats and their stopping, which add them and say where they are.
// The hub follows what each one does from its summary stream.
var defaultEvents = []string{"instance.*"}

// requestTimeout is how long a running AgentAPI has to answer.
const requestTimeout = 5 * time.Second

// options are the flags every hub subcommand shares.
type options struct {
	configPath  string
	registryDir string
	apiToken    string
}

func (o *options) addFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&o.configPath, "config", "", "Config file (default ~/.agentapi/config.yaml)")
	cmd.Flags().StringVar(&o.registryDir, "registry-dir", "", "Registry directory of the running AgentAPIs (default ~/.agentapi/instances)")
	cmd.Flags().StringVar(&o.apiToken, "api-token", "", "Token for the running AgentAPIs that require one (default $AGENTAPI_API_TOKEN)")
}

func (o *options) resolve() error {
	var err error
	if o.configPath == "" {
		if o.configPath, err = userconfig.DefaultPath(); err != nil {
			return err
		}
	}
	if o.registryDir == "" {
		if o.registryDir, err = registry.DefaultDir(); err != nil {
			return err
		}
	}
	if o.apiToken == "" {
		o.apiToken = os.Getenv("AGENTAPI_API_TOKEN")
	}
	return nil
}

// HubCmd is agentapi hub.
func HubCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hub",
		Short: "Run a hub that watches many AgentAPIs, or connect this machine's to one",
		Long: "A hub watches many AgentAPIs: it receives their webhook events. agentapi hub join writes the hub's " +
			"webhook into ~/.agentapi/config.yaml, which agentapi server reads when it starts, so the AgentAPIs this " +
			"user starts, also after a restart, report to the hub; it also applies it to the ones running now.",
	}
	cmd.AddCommand(joinCmd(), rotateCmd(), leaveCmd(), statusCmd(), serveCmd(), restoreCmd())
	return cmd
}

func joinCmd() *cobra.Command {
	var (
		opts        options
		secret      string
		code        string
		events      []string
		publicURL   string
		noCheck     bool
		allowUpdate bool
	)
	cmd := &cobra.Command{
		Use:   "join <hub webhook URL>",
		Short: "Report to a hub: now and whenever an AgentAPI starts",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.resolve(); err != nil {
				return err
			}
			hubURL := args[0]
			if err := checkURL(hubURL); err != nil {
				return err
			}
			if code == "" {
				code = os.Getenv("AGENTAPI_HUB_JOIN_CODE")
			}
			if code != "" && secret != "" {
				return errors.New("give a join code (--code) or the hub's shared secret (--secret), not both")
			}
			if secret == "" && code == "" {
				secret = os.Getenv("AGENTAPI_HUB_SECRET")
			}
			out := cmd.OutOrStdout()
			switch {
			case code != "" && noCheck:
				return errors.New("a join code is traded with the hub for this machine's key, so it needs the hub: leave out --no-check")
			case code == "" && secret == "":
				_, _ = fmt.Fprintln(out, "Warning: without a join code (--code) the hub can't tell the events are this machine's.")
			case code == "":
				_, _ = fmt.Fprintln(out, "Warning: joining with the hub's shared secret, which every machine that joined this way shares; "+
					"join with a join code (--code, from the hub's page) to give this machine a key of its own.")
			}
			expandedURL, err := expandIP(out, hubURL, publicURL)
			if err != nil {
				return err
			}
			if publicURL != "" {
				if err := checkURL(instanceapi.ExpandPublicURL(expandedURL, 1)); err != nil {
					return fmt.Errorf("--public-url: %w", err)
				}
			}
			machine := ""
			if !noCheck {
				if err := checkReach(out, hubURL, expandedURL); err != nil {
					return err
				}
				if code != "" {
					if machine, err = hubjoin.MachineName(); err != nil {
						return err
					}
					own, err := hubjoin.NewKeyPair()
					if err != nil {
						return err
					}
					if secret, err = hubjoin.Enroll(cmd.Context(), hubURL, code, machine, own); err != nil {
						return err
					}
					_, _ = fmt.Fprintf(out, "The hub gave %s a key of its own (fingerprint %s).\n", machine, instanceapi.Fingerprint(secret))
				}
				if err := checkHub(cmd.Context(), hubURL, secret); err != nil {
					return fmt.Errorf("%w\n(--no-check joins without checking, for a hub that doesn't run yet)", err)
				}
				_, _ = fmt.Fprintf(out, "The hub at %s took a signed test event.\n", hubURL)
			}
			if err := saveJoin(opts.configPath, hubURL, secret, machine, events, publicURL, allowUpdate); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(out, "Wrote the hub to %s: AgentAPIs that start from now on report to %s.\n", opts.configPath, hubURL)
			if allowUpdate {
				reportUpdates(out)
			}
			return applyToRunning(cmd.Context(), out, opts, webhookChange{URL: hubURL, Events: &events, Secret: &secret, PublicURL: publicURL})
		},
	}
	opts.addFlags(cmd)
	cmd.Flags().StringVar(&code, "code", "", "Join code from the hub's page (Add, or Hub settings → Machines), which the hub trades for this machine's own key (default $AGENTAPI_HUB_JOIN_CODE)")
	cmd.Flags().StringVar(&secret, "secret", "", "The hub's shared secret, which signs the events instead of a key of this machine's (default $AGENTAPI_HUB_SECRET); deprecated: use --code")
	cmd.Flags().StringSliceVar(&events, "events", defaultEvents, "Events to send to the hub; it needs only instance.*, and follows the rest from each AgentAPI's summary")
	cmd.Flags().BoolVar(&noCheck, "no-check", false, "Join without checking that the hub takes this machine's events (for a hub that doesn't run yet)")
	cmd.Flags().StringVar(&publicURL, "public-url", "", "Where the hub reaches this machine's AgentAPIs, such as http://{ip}:{port} or http://dev-1.vpn:{port}: {port} and {hostname} are filled in for each, and {ip} with this machine's IPv4 address on the route to the hub, which follows it when DHCP gives the machine another")
	cmd.Flags().BoolVar(&allowUpdate, "allow-update", false, "Also let the hub update this machine's AgentAPIs to the latest release (allow-update: true in the config file, which leave keeps)")
	return cmd
}

// expandIP is publicURL with {ip} filled in as the AgentAPIs fill it in
// now, for the checks; it says what {ip} is.
func expandIP(out io.Writer, hubURL, publicURL string) (string, error) {
	if !instanceapi.HasIP(publicURL) {
		return publicURL, nil
	}
	ip, err := resolveIP(hubURL)
	if err != nil {
		return "", fmt.Errorf("--public-url: no address of this machine for {ip}: %w", err)
	}
	_, _ = fmt.Fprintf(out, "{ip} is %s now, the address this machine reaches the hub from; the AgentAPIs look it up again when it changes.\n", ip)
	return instanceapi.ExpandIP(publicURL, ip), nil
}

// saveJoin writes the hub into the config file at path: its URL, events
// and secret or machine key (none removes it) with the machine it is for,
// and the public URL and allow-update when set.
func saveJoin(path, hubURL, secret, machine string, events []string, publicURL string, allowUpdate bool) error {
	config, err := userconfig.Load(path)
	if err != nil {
		return err
	}
	config[keyURL] = hubURL
	config[keyEvents] = events
	if publicURL != "" {
		config[keyPublic] = publicURL
	}
	if secret != "" {
		config[keySecret] = secret
	} else {
		delete(config, keySecret)
	}
	if machine != "" {
		config[hubjoin.ConfigMachine] = machine
	} else {
		delete(config, hubjoin.ConfigMachine)
	}
	if allowUpdate {
		config[keyAllowUpdate] = true
	}
	return userconfig.Save(path, config)
}

// reportUpdates says what allow-update: true does, and what this machine's
// agentapi needs first if it can't replace itself.
func reportUpdates(out io.Writer) {
	_, _ = fmt.Fprintln(out, "The hub can update the AgentAPIs that start from now on; restart the running ones to let it update them too (agentapi restart --all).")
	exe, err := os.Executable()
	if err != nil {
		return
	}
	program, err := selfupdate.Locate(exe)
	if err != nil {
		return
	}
	if blocked := program.Blocked(); blocked != "" {
		_, _ = fmt.Fprintf(out, "The hub can't update them yet: AgentAPI %s\n", blocked)
	}
}

func leaveCmd() *cobra.Command {
	var opts options
	cmd := &cobra.Command{
		Use:   "leave",
		Short: "Stop reporting to the hub",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.resolve(); err != nil {
				return err
			}
			config, err := userconfig.Load(opts.configPath)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if config[keyURL] == nil {
				_, _ = fmt.Fprintf(out, "%s names no hub.\n", opts.configPath)
			} else {
				delete(config, keyURL)
				delete(config, keySecret)
				delete(config, hubjoin.ConfigMachine)
				delete(config, keyEvents)
				delete(config, keyPublic)
				if err := userconfig.Save(opts.configPath, config); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(out, "Removed the hub from %s.\n", opts.configPath)
			}
			empty, none := "", []string{}
			return applyToRunning(cmd.Context(), out, opts, webhookChange{URL: "", Events: &none, Secret: &empty})
		},
	}
	opts.addFlags(cmd)
	return cmd
}

func statusCmd() *cobra.Command {
	var opts options
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the hub in the config file and where the running AgentAPIs report",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.resolve(); err != nil {
				return err
			}
			config, err := userconfig.Load(opts.configPath)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if hubURL, ok := config[keyURL].(string); ok && hubURL != "" {
				_, _ = fmt.Fprintf(out, "Hub: %s (%s; %s)\n", hubURL, opts.configPath, signedWith(config))
			} else {
				_, _ = fmt.Fprintf(out, "Hub: none in %s\n", opts.configPath)
			}
			entries, err := localEntries(opts.registryDir)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				var current webhookConfig
				status := ""
				if err := call(cmd.Context(), entry, opts.apiToken, http.MethodGet, nil, &current); err != nil {
					status = err.Error()
				} else if current.URL == "" {
					status = "no webhook"
				} else {
					status = "reports to " + current.URL
				}
				_, _ = fmt.Fprintf(out, "  %s (%s, %s): %s\n", displayName(entry), entry.AgentType, entry.URL, status)
			}
			return nil
		},
	}
	opts.addFlags(cmd)
	return cmd
}

// signedWith says what the config file signs the events with.
func signedWith(config userconfig.Config) string {
	key, _ := config[keySecret].(string)
	switch {
	case key == "":
		return "unsigned"
	case instanceapi.IsMachineKey(key):
		machine, _ := config[hubjoin.ConfigMachine].(string)
		return fmt.Sprintf("signed with the key of %s, fingerprint %s", machine, instanceapi.Fingerprint(key))
	default:
		return "signed with the hub's shared secret: join again with a join code for a key of this machine's own"
	}
}

// checkURL refuses what isn't an http or https URL.
func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("the hub's webhook URL must be an http or https URL, not %q", raw)
	}
	return nil
}

// webhookConfig is what GET /webhook returns, as far as the hub cares.
type webhookConfig struct {
	URL            string   `json:"url"`
	TimeoutSeconds int      `json:"timeout_seconds"`
	MaxAttempts    int      `json:"max_attempts"`
	Events         []string `json:"events"`
}

// webhookChange is the change of a running AgentAPI's webhook.
type webhookChange struct {
	URL    string
	Events *[]string
	Secret *string
	// PublicURL, if set, may hold {port}, {hostname} and {ip}, which the
	// AgentAPIs fill in again whenever the machine's address changes.
	PublicURL string
}

// resolveIP is the address {ip} stands for on the route to the hub.
var resolveIP = func(hubURL string) (string, error) {
	return (&netaddr.Resolver{}).Resolve(netaddr.Target(hubURL))
}

// applyToRunning changes the webhook of the AgentAPIs running on this
// machine, keeping their timeout and attempts.
func applyToRunning(ctx context.Context, out io.Writer, opts options, change webhookChange) error {
	entries, err := localEntries(opts.registryDir)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		_, _ = fmt.Fprintln(out, "No running AgentAPI is registered here.")
		return nil
	}
	var failed []string
	for _, entry := range entries {
		err := applyTo(ctx, entry, opts.apiToken, change)
		if err != nil {
			failed = append(failed, displayName(entry))
			_, _ = fmt.Fprintf(out, "  %s (%s): %v\n", displayName(entry), entry.URL, err)
			continue
		}
		_, _ = fmt.Fprintf(out, "  %s (%s): applied\n", displayName(entry), entry.URL)
	}
	if len(failed) > 0 {
		return fmt.Errorf("couldn't change %s now; they apply the config file when they restart", strings.Join(failed, ", "))
	}
	return nil
}

// applyTo changes entry's webhook.
func applyTo(ctx context.Context, entry registry.Entry, token string, change webhookChange) error {
	var current webhookConfig
	if err := call(ctx, entry, token, http.MethodGet, nil, &current); err != nil {
		return err
	}
	body := map[string]any{
		"url":             change.URL,
		"timeout_seconds": max(current.TimeoutSeconds, 1),
		"max_attempts":    max(current.MaxAttempts, 1),
	}
	if change.Events != nil {
		body["events"] = *change.Events
	}
	if change.Secret != nil {
		body["secret"] = *change.Secret
	}
	if change.PublicURL != "" {
		body["public_url"] = instanceapi.ExpandPublicURL(change.PublicURL, entry.Port)
	}
	return call(ctx, entry, token, http.MethodPut, body, nil)
}

// call sends a request to /webhook of the AgentAPI entry names: at its
// URL, or else at its port on localhost. Its URL may be its public URL,
// with an address the machine no longer has (DHCP gave it another).
func call(ctx context.Context, entry registry.Entry, token, method string, body, out any) error {
	if entry.AuthRequired && token == "" {
		return errors.New("needs an API token (--api-token)")
	}
	base := strings.TrimRight(entry.URL, "/")
	err := callAt(ctx, base, token, method, body, out)
	var unreachable *unreachableError
	if local := fmt.Sprintf("http://127.0.0.1:%d", entry.Port); errors.As(err, &unreachable) && entry.Port > 0 && local != base {
		if callAt(ctx, local, token, method, body, out) == nil {
			return nil
		}
	}
	return err
}

// unreachableError: no answer came.
type unreachableError struct{ err error }

func (e *unreachableError) Error() string { return "unreachable: " + e.err.Error() }
func (e *unreachableError) Unwrap() error { return e.err }

// callAt sends a request to base's /webhook.
func callAt(ctx context.Context, base, token, method string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+"/webhook", reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return &unreachableError{err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
		return fmt.Errorf("%s /webhook: %s %s", method, resp.Status, strings.TrimSpace(string(detail)))
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// localEntries are the registered AgentAPIs of this machine: a registry
// directory shared between machines holds others' too.
func localEntries(dir string) ([]registry.Entry, error) {
	entries, err := registry.List(dir)
	if err != nil {
		return nil, err
	}
	hostname, _ := os.Hostname()
	return slices.DeleteFunc(entries, func(e registry.Entry) bool { return e.Hostname != "" && e.Hostname != hostname }), nil
}

func displayName(entry registry.Entry) string {
	if entry.Name != "" {
		return entry.Name
	}
	return entry.ID
}
