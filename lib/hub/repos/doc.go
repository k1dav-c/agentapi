// Package repos keeps which git repositories the hub's instances have: the
// last report of each (instanceapi.EventGitRepos), in memory and as a
// document of the hub's database, so a hub that starts again knows them at
// once.
//
// [Repos.Take] takes a report, which lib/hub checked the signature of, and
// [Repos.Forget] drops an instance's as the hub forgets it. [Repos.List]
// puts together what the agents of one machine say of the same clone, for
// GET /api/repos ([Repos.Mount]), which the page's hand-out box reads, and
// [Repos.Find] answers an agent's list_agents. A mutex guards the reports;
// it is held while nothing else is called.
package repos
