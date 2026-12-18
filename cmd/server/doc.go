// Package server implements `agentapi server [flags] -- <agent command>`:
// it resolves the settings, builds the agent's adapter and runs
// lib/httpapi's server until a signal stops it.
//
// # Settings
//
// Flags come from the command line, then AGENTAPI_* variables, then the
// config file (--config, ~/.agentapi/config.yaml; userconfig.go), through
// viper. A leading ~ in a path setting is the home directory, and {port}
// and {hostname} in --state-db, --pid-file and --public-url are filled in;
// {ip} is left to the webhook dispatcher. The agent type is --type, else
// the agent command's name; any other agent is refused. Without
// --state-db a server gets a default one beside the config file, named
// after its port, agent and working directory (defaultStateDB).
//
// # Agents
//
// agentSpecs (agents.go) is the table of agent types: each one's adapter
// factory, whether it runs on model providers or accounts, and the command
// that updates its CLI. nativeFactory builds the native.Factory from it;
// gitDraftAgent (agent.go) picks the lib/gitdraft agent. Adding an agent
// type follows the checklist in CLAUDE.md.
//
// # Signals and restarts
//
// SIGINT, SIGTERM and SIGHUP shut down; SIGUSR1 flushes the state
// database. SIGUSR2, or an update through the API, restarts the server in
// place (reexec.go, selfExec): it runs the new program with --version and
// the hidden --validate (validate.go, which checks the settings without
// starting anything), and only if both pass stops and execs it with the
// same arguments and environment. A generated API token, a sent initial
// prompt and, without a state database, the agent's session go along in
// AGENTAPI_GENERATED_API_TOKEN, AGENTAPI_INITIAL_PROMPT_SENT and
// AGENTAPI_RESUME_SESSION, which the new program takes out of its
// environment.
package server
