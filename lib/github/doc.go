// Package github is the hub's GitHub App, with the standard library only.
// It registers the App from a manifest ([Client.ConvertManifest]), signs
// the App's RS256 JWT ([Client.JWT]), gets installation tokens for one
// repository ([Client.RepoToken]) or a whole installation
// ([Client.InstallationToken]), and makes the hub's REST calls as the App
// through [As] ([Client.With]): repositories, issues and their comments.
//
// A [Client] keeps each repository's token until five minutes before it
// expires, and its installation; [Client.Forget] drops them when the App
// changes. A token asks for [Permissions] alone, whatever the App was
// granted. The client's lock guards these caches and is never held across a
// request.
//
// lib/hub/issues uses it, and lib/hub names its types GitHub* in the hub's
// schema.
package github
