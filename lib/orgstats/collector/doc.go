// Package collector is an organization's statistics collector (agentapi
// stats serve): it takes the daily figures of the hubs whose people turned
// that on (lib/orgstats), and shows how the organization uses Tendyard,
// person by person.
//
//   - collector.go: [Collector], its routes and the viewers' sign-in.
//   - store.go: its SQLite database: the people, each with the hash of a
//     key, and each one's days as reported.
//   - stats.go: the figures of a range ([StatsBody]), worked out of the
//     days as they are read.
//
// It has two doors. A person's key opens [orgstats.Path] alone: report,
// see whose the reports are, and erase them. The collector's token signs a
// browser in to the rest: the figures and the people. Neither reaches a
// hub: the collector calls nobody, and knows no hub's address.
//
// The chat's build, which it serves too, has its page at stats/
// (chat/src/app/stats). lib/hub's schema has its bodies ([WireTypes]), for
// the page's types.
package collector
