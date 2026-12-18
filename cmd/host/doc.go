// Package host implements agentapi host: the launcher that starts a
// Tendyard instance for each GitHub issue a hub dispatches to this machine (see
// lib/host), the systemd user service that runs it, and the git credential
// helper and gh token its jobs use.
//
// serve runs lib/host's launcher; install and uninstall write and remove
// its systemd user service, with KillMode=process so the jobs' Tendyard
// instances outlive a restart of the launcher; status asks the running
// launcher. The hidden git-credential and gh-token commands are what the
// jobs' git and gh call to get a GitHub token over the launcher's socket.
package host
