// Package selfupdatetest serves a fake latest Tendyard release for tests
// ([NewRelease]: a fake GitHub whose latest release redirects to a release
// with the platform's binary and its checksums.txt), and writes fake
// agentapi programs that print their version ([WriteProgram], [Script]).
package selfupdatetest
