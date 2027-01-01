// Package hostapi is the contract between agentapi host (lib/host), which
// runs on a machine, and the hub it reports to: the usage report of every
// agent session on the machine ([UsageReportPath], [UsageReport],
// [UsageScope], [UsageReportResponse]), which lib/hub and lib/hub/usage
// take.
//
// It holds types only, and imports only lib/instanceapi (the spend's types)
// of this repository, so the hub depends on it rather than on lib/host.
package hostapi
