// Package host implements agentapi host, which reports to the hub what the
// agents on this machine used (see lib/host), and the systemd user service
// that runs it.
//
// serve runs lib/host's reporter; install and uninstall write and remove
// its service; status says what it reports to and whether the service runs.
package host
