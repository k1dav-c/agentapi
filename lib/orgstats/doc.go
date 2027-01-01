// Package orgstats is what a hub reports to its person's organization, when
// that person turned it on: the contract between the hub (lib/hub/orgreport)
// and the collector (lib/orgstats/collector, agentapi stats serve).
//
// A hub is one person's. Its daily report ([Report], one [Day] for each UTC
// day) has numbers only, each under a name from a closed list: an agent
// type, a model of the agents' makers ([ModelName]; any other is "other"),
// or an event of the insights' vocabulary (lib/insights). There is no field
// for text, so a question, an answer, a project, a repository, a file, a
// machine's name, an account or a key can't be in one, and [Decode] refuses
// a report with anything else.
//
// The organization makes each person a key, and gives it as a link
// (<collector>[JoinPath]#<key>). The key only lets its holder report, see
// whose reports they are ([Identity]) and erase them; nothing in the
// contract goes from the collector to the hub but that.
//
// It imports only lib/insights of this repository.
package orgstats
