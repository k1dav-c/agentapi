// Package hostapi is the contract between the issue dispatch's launcher
// (lib/host, agentapi host serve) and the hub that calls it
// (lib/dispatch):
//
//   - a job's [Key] (owner/name#issue; [ParseKey], [ParseRepo]), with its
//     branch agent/issue-<n> and the slug the launcher's routes use;
//   - the launcher API's bodies: [StartRequest], [StartResponse],
//     [MessageRequest], [HostInfo], [JobsResponse] and [JobInfo] with its
//     [JobState];
//   - [StartTimeout], how long a hub waits for POST /jobs: the launcher's
//     git, then the job's instance;
//   - the launcher's signed host.* events ([HostEventData]) and its
//     request for a job's GitHub token ([HubTokenPath], [HubTokenRequest],
//     [Token]);
//   - the launcher's usage report of its machine ([UsageReportPath],
//     [UsageReport], [UsageScope], [UsageReportResponse]), which lib/hub
//     and lib/hub/usage take.
//
// It holds types and small pure functions only, and imports only lib/util
// and lib/instanceapi (the spend's types) of this repository, so the hub
// depends on it rather than on the launcher. The hub's schema names its types Launcher* (lib/hub's
// schemaNamer).
package hostapi
