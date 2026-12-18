// Package registry lists the Tendyard instances running on a machine. Each
// server writes an entry file into a directory ([DefaultDir],
// ~/.agentapi/instances; --registry, --registry-dir) when it starts serving
// and removes it when it stops, so a client that watches many finds them
// without being told.
//
// An [Entry] is who the instance is (instanceapi.WebhookInstance), where a
// client reaches it, its PID and when that process started. It holds no
// secret: whether the API needs a token, not the token. [Write] replaces
// the file at once (lib/atomicfile). [List] returns the entries, earliest
// first, and removes those whose process is gone, including one whose PID
// another process got since ([ProcessStart] differs, on Linux and macOS).
//
// lib/httpapi writes the server's entry; agentapi list, restart and
// hub join (cmd/list, cmd/restart, cmd/hub) read them.
package registry
