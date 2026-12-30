// Package userconfig reads and writes the user's settings file,
// ~/.agentapi/config.yaml ([DefaultPath]). A [Config] holds the flags of
// agentapi server by name; they apply to every server the user starts,
// below a flag or an AGENTAPI_* variable (cmd/server/userconfig.go). A
// setting there outlives a restart that runs the same command line, such
// as a Coder workspace's start script.
//
// [Load] reads the file; a missing one has no settings. [Save] replaces it
// at once through lib/atomicfile, readable by its owner only, since it may
// hold a webhook secret. Comments in the file are not kept.
//
// agentapi hub join, rotate and leave write a hub's webhook into it, with
// the machine's own key as its secret (and hub-machine, the machine it is
// for), as does a server the hub gives a key (POST /hub/key), and agentapi update can write allow-update. lib/provider reads its
// providers section and lib/host its host section, which agentapi server
// skips.
package userconfig
