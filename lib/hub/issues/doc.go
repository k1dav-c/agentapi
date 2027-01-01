// Package issues is the hub's GitHub side: its GitHub App, and the issues
// of the repositories the App is installed on, which the hub's page lists,
// opens, comments on and hands to an agent (a hand-out of lib/hub/tasks,
// which this package has no part in).
//
// [Service] has the App's setup (app.go: the manifest flow of
// /github/connect, /github/callback and /github/setup, each step with a
// one-time state good for ten minutes) and the issues' routes
// (issues.go). [Service.Mount] adds them for signed-in browsers. Everything
// written to GitHub, an issue or a comment, is the App's, and only what a
// signed-in user sent.
//
// The App is one document of the hub's database, behind [Store], written at
// once on a change; its private key never leaves the hub. Its tokens are
// lib/github's, which ask for github.Permissions alone: an App that a hub
// before 7.0 registered with more keeps working, with no more than these.
//
// Service.mu guards the App and the states, and isn't held across a
// request. lib/hub mounts it when Config.Issues is set, which agentapi hub
// serve always does; [WireTypes] are its bodies for the hub's schema.
package issues
