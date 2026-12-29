// Package gitrepos finds the git repositories a machine has, for the hub
// (instanceapi.GitReposReport): which agent can work on a repository is
// then a question of who has it.
//
// [Scan] looks at the directory an agent works in, the repository around it
// and three levels below. It reads git's own files (HEAD, the origin's URL
// in the config) and when they last changed, never a file of the
// repository, and runs no command. Of a remote's URL it keeps the host and
// the path, so credentials in it stay on the machine.
//
// lib/httpapi scans and sends (gitrepos.go there); lib/hub/repos keeps what
// comes. The launcher finds the clones it starts jobs in by itself
// (lib/host.ScanRepos).
package gitrepos
