// Package hubsync is how a Tendyard gets something secret from the hub it
// reports to: the model providers with their keys (lib/provider) and the
// login tokens of its machine (lib/hublogin).
//
// [Sync] posts its [Route] to the hub every minute ([Sync.Run]), naming its
// machine and signed with the webhook's secret as webhook events are: the
// machine's own key, or the hub's shared secret. The answer ([Answer]) is
// sealed with AES-256-GCM under a key derived from that secret and the
// route's Info ([Seal], [Open]), so an answer of one route doesn't open as
// another's, and carries a proof bound to the request's nonce, so an older
// answer can't be replayed; one without it is refused.
//
// Each answer is kept, sealed, in CachePath, and [Sync.Restore] puts it back
// before the first sync. A new secret at the same URL is the same hub (the
// machine moved to its own key, or rotated it): a cache it can't open goes
// quietly. When the hub changes (another URL, or none), Sync drops what the
// previous one answered, with the cache, and calls OnChange.
//
// Which hub to trust is the caller's: Hub must be provider.JoinedHub's, not
// the webhook PUT /webhook set, which any client of the API can change.
//
// A launcher's request for a job's GitHub token (hostapi.HubTokenPath) gets
// its answer sealed the same way ([Answer], [Response.Open]), without a
// Sync.
//
// A Sync is used by one goroutine; it holds no lock. lib/hub answers with
// [Answer].
package hubsync
