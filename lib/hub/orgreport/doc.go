// Package orgreport reports the hub's daily figures to its person's
// organization, once that person turned it on with the link the
// organization gave them (lib/orgstats has the contract).
//
// [Service.Mount] has the page's routes: look where a link leads and what
// would go there, turn reporting on, and turn it off, erasing what was
// reported or not. Nothing leaves the hub before it is turned on: looking a
// link up sends only its key. [Service.Run] then sends each UTC day once it
// is over, from the day reporting was turned on, and the two days before it
// again, as figures of an instance that was away come late. A report that
// fails is tried again every half hour, and the days it missed go with the
// next, up to [orgstats.MaxDays].
//
// The figures of a day come from [Config].Day, which lib/hub puts together
// from the usage history, the task cards and the insights; GET
// /api/org-report/day shows the page that very value.
package orgreport
