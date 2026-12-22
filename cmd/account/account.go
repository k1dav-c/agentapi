package account

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/userconfig"
)

// Cmd returns `agentapi account` with its subcommands.
func Cmd() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:   "account",
		Short: "Manage the Claude Code and Codex accounts the agent can run on",
		Long: "An account is a directory, ~/.agentapi/accounts/<agent>/<name>, that Claude Code (CLAUDE_CONFIG_DIR) or " +
			"Codex (CODEX_HOME) runs with. It shares the session logs, history, settings and skills with the agent's own " +
			"directory, the account named default, and keeps its own credentials. A server switches its agent between " +
			"accounts on the same conversation (the chat's Account menu, PUT /settings), and by itself when " +
			"a usage limit stops it (--account-auto-switch=false turns that off).",
	}
	cmd.PersistentFlags().StringVar(&configPath, "config", "", "Config file; the accounts are in the accounts directory beside it (default ~/.agentapi/config.yaml)")
	root := func() (string, error) {
		path := configPath
		if path == "" {
			var err error
			if path, err = userconfig.DefaultPath(); err != nil {
				return "", err
			}
		}
		return accounts.Root(path), nil
	}
	cmd.AddCommand(addCmd(root), listCmd(root), removeCmd(root))
	return cmd
}

func store(root func() (string, error), agent string) (accounts.Store, error) {
	a, err := accounts.ParseAgent(agent)
	if err != nil {
		return accounts.Store{}, err
	}
	dir, err := root()
	if err != nil {
		return accounts.Store{}, err
	}
	return accounts.Store{Root: dir, Agent: a}, nil
}

func addCmd(root func() (string, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "add <claude|codex> [name]",
		Short: "Create an account, or link what it shares again",
		Long: "Creates the account's directory with links to what the accounts share, and prints the command that signs " +
			"it in, which you run yourself. Running it again for an account links what the agent's own directory has " +
			"gained since, and leaves what the account has of its own. Without a name it is named account-<n>, and the " +
			"chat calls it by its login once it is signed in.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			s, err := store(root, args[0])
			if err != nil {
				return err
			}
			if len(args) == 1 {
				created, err := s.Create("")
				if err != nil {
					return err
				}
				writeAdded(cmd.OutOrStdout(), s, created.Account.Name, created.Account.Dir, created.Links)
				return nil
			}
			dir, links, err := s.Add(args[1])
			if err != nil {
				return err
			}
			writeAdded(cmd.OutOrStdout(), s, args[1], dir, links)
			return nil
		},
	}
}

// writeAdded tells what add did and how to sign the account in.
func writeAdded(out io.Writer, s accounts.Store, name, dir string, links []accounts.Link) {
	home, _ := s.DefaultDir()
	_, _ = fmt.Fprintf(out, "The %s account %s is %s.\n", s.Agent, name, dir)
	linked, kept, failed := accounts.Shared(links)
	for _, l := range failed {
		_, _ = fmt.Fprintf(out, "Couldn't share %s: %v\n", l.Name, l.Err)
	}
	if len(linked) > 0 {
		_, _ = fmt.Fprintf(out, "Shared with %s: %s.\n", home, strings.Join(linked, ", "))
	}
	if len(kept) > 0 {
		_, _ = fmt.Fprintf(out, "The account's own (remove them and run add again to share %s's): %s.\n", home, strings.Join(kept, ", "))
	}
	_, _ = fmt.Fprintf(out, "\nSign it in yourself:\n\n  %s\n\n", s.LoginCommand(name))
	if s.Agent == accounts.Claude {
		_, _ = fmt.Fprintf(out, "or run `%s=%s claude` and /login there.\n", s.HomeVariable(), accounts.ShellQuote(dir))
	} else {
		_, _ = fmt.Fprintln(out, "--device-auth signs in with a code on any device; `codex login` opens a browser on this machine.")
	}
}

func listCmd(root func() (string, error)) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "list [claude|codex]",
		Short: "List the accounts and whether each is signed in",
		Long: "Lists each agent's accounts, default first, with whether its credentials are there and who it is signed in as. It " +
			"reads the files only; whether they still work, the agent finds out when it starts.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			agents := accounts.Agents
			if len(args) == 1 {
				a, err := accounts.ParseAgent(args[0])
				if err != nil {
					return err
				}
				agents = []accounts.Agent{a}
			}
			dir, err := root()
			if err != nil {
				return err
			}
			all := map[string][]accounts.Account{}
			for _, a := range agents {
				list, err := accounts.Store{Root: dir, Agent: a}.List()
				if err != nil {
					return err
				}
				all[string(a)] = list
			}
			if jsonOutput {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(all)
			}
			return writeList(cmd.OutOrStdout(), agents, all)
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print JSON: the accounts by agent")
	return cmd
}

func writeList(out io.Writer, agents []accounts.Agent, all map[string][]accounts.Account) error {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "AGENT\tACCOUNT\tSIGNED IN\tLOGIN\tDIRECTORY")
	for _, a := range agents {
		for _, account := range all[string(a)] {
			signedIn := "no"
			if account.SignedIn {
				signedIn = "yes"
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", a, account.Name, signedIn, login(account), account.Dir)
		}
	}
	return w.Flush()
}

// login is who the account is signed in as: its email address, with the
// organization or plan its files name; "-" when they don't say.
func login(a accounts.Account) string {
	if a.Identity == nil || a.Identity.Label == "" {
		return "-"
	}
	for _, detail := range []string{a.Identity.Organization, a.Identity.Plan} {
		if detail != "" && detail != a.Identity.Label {
			return fmt.Sprintf("%s (%s)", a.Identity.Label, detail)
		}
	}
	return a.Identity.Label
}

func removeCmd(root func() (string, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <claude|codex> <name>",
		Short: "Remove an account's directory",
		Long: "Removes the account's directory: its credentials and its own state, and the links in it, not the shared " +
			"session logs and settings they point to. A server running its agent on the account starts it on default " +
			"next time.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			s, err := store(root, args[0])
			if err != nil {
				return err
			}
			if args[1] == accounts.Default {
				return errors.New("default is the agent's own directory; it can't be removed")
			}
			if err := s.Remove(args[1]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Removed the %s account %s.\n", s.Agent, args[1])
			return nil
		},
	}
}
