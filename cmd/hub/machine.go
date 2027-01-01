package hub

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/coder/agentapi/lib/hubjoin"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/userconfig"
)

func rotateCmd() *cobra.Command {
	var opts options
	cmd := &cobra.Command{
		Use:   "rotate",
		Short: "Give this machine a new key on the hub; the old one stops working",
		Long: "Asks the hub in the config file for a new key for this machine, signed with the one it has (from " +
			"agentapi hub join --code), writes it to the config file and applies it to the AgentAPIs running now. " +
			"The usage reporter reads it from the config file. The old key stops working at once.",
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
			machine, _ := config[hubjoin.ConfigMachine].(string)
			if machine == "" {
				if machine, err = hubjoin.MachineName(); err != nil {
					return err
				}
			}
			fresh, err := hubjoin.Rotate(cmd.Context(), hubURL, key, machine)
			if err != nil {
				return err
			}
			config[keySecret] = fresh
			config[hubjoin.ConfigMachine] = machine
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
