// Package version holds the version of the agentapi binary. [Version] stays
// 0.0.0-dev in source; builds stamp the release with -ldflags -X (make
// build uses the latest vX.Y.Z tag). The server, the hub, the usage reporter
// and the commands report it.
package version
