package hub

import (
	"context"
	"time"

	"github.com/go-chi/chi/v5"
)

// part is one of the hub's features or stores, as the hub drives it: what
// it doesn't need stays nil.
type part struct {
	// name is its field of Hub.
	name string
	// run works in the background until ctx ends.
	run func(ctx context.Context)
	// maintain is called every maintenanceInterval.
	maintain func(now time.Time)
	// mount adds its routes, behind a session.
	mount func(r chi.Router)
	// close writes what the database doesn't have yet.
	close func() error
}

// parts are the hub's parts, the one list Run, maintain, routes and Close
// go through: a new one is made in newHub and driven from here
// (TestEveryPartIsDriven finds what one is missing). They close in this
// order.
func (h *Hub) parts() []part {
	now := h.clock.Now
	clock := func() time.Time { return now() }
	parts := []part{
		// First: the spans of work it ends go to the usage history.
		{name: "store", maintain: func(time.Time) { h.store.refreshWork() }, mount: h.mountInstances, close: h.store.close},
		{name: "activity", mount: func(r chi.Router) { h.activity.Mount(r, h.store.workingNow) }, close: h.activity.Close},
		{
			name:     "usage",
			run:      func(ctx context.Context) { h.usage.Run(ctx, h.fetchSpendHistory, h.clock) },
			maintain: h.usage.Maintain,
			mount:    func(r chi.Router) { h.usage.Mount(r, h.store.workingNow) },
			close:    h.usage.Close,
		},
		{name: "limits", mount: func(r chi.Router) { h.limits.Mount(r, clock) }, close: h.limits.Close},
		{name: "drift", maintain: h.drift.Maintain, close: h.drift.Close},
		{name: "insights", maintain: h.insights.Maintain, mount: func(r chi.Router) { h.insights.Mount(r, clock) }, close: h.insights.Close},
		{name: "tasks", mount: func(r chi.Router) { h.tasks.Mount(r, clock, h.taskInstances()) }},
		{name: "repos", mount: func(r chi.Router) { h.repos.Mount(r, h.machineOf) }, close: h.repos.Close},
		{name: "providers", run: h.providers.Run, mount: h.providers.Mount},
		{name: "logins", mount: h.logins.Mount},
		{name: "orgReport", run: h.orgReport.Run, mount: h.orgReport.Mount},
		{name: "machines", mount: h.mountMachines, close: h.machines.Close},
		{name: "push", run: h.notifyPush, mount: h.mountPush, close: h.push.devices.close},
		{name: "push sessions", run: h.notifyEnded},
	}
	if h.backups != nil {
		parts = append(parts, part{name: "backups", run: h.backups.Run})
	}
	if d := h.config.Dispatch; d != nil {
		// Its caller closes it.
		parts = append(parts,
			part{name: "dispatch", run: func(ctx context.Context) { h.notifyIssues(ctx, d) }, maintain: func(time.Time) { d.CheckOnline() }, mount: d.MountSession},
			part{name: "sightings", run: func(ctx context.Context) { h.sightings.run(ctx, d.Saw) }},
			part{name: "issue counts", run: func(ctx context.Context) { h.activity.Counts.CountIssues(ctx, d, h.clock) }},
		)
	}
	return parts
}
