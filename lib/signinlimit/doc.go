// Package signinlimit slows down guessing a server's token: a [Limiter]
// counts each client's wrong tokens, and [Limiter.RetryAfter] says how long
// one with too many waits. [Client] tells the clients apart, and [Refuse]
// answers one that must wait. The hub (lib/hub) and the organization's
// statistics collector (lib/orgstats/collector) use it.
package signinlimit
