package activity

import (
	"net/http"
	"reflect"

	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/hubdb"
)

// WireTypes are the bodies of the activity's routes, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[activityBody](),
	reflect.TypeFor[wrappedBody](),
}

// Activity answers GET /api/activity and GET /api/wrapped from the usage
// history, with the dispatch's counts.
type Activity struct {
	usage *usage.Usage
	// Counts are the dispatch's counts; lib/hub runs its CountIssues.
	Counts *Counts
}

// New returns the activity of u, with the dispatch's counts kept in db
// (nil keeps none).
func New(db *hubdb.DB, u *usage.Usage) (*Activity, error) {
	counts, err := newCounts(db)
	if err != nil {
		return nil, err
	}
	return &Activity{usage: u, Counts: counts}, nil
}

// Close writes what the counts' database is behind on.
func (a *Activity) Close() error {
	return a.Counts.Close()
}

// Mount adds the activity's routes for signed-in browsers, with the work
// going on as ongoing has it.
func (a *Activity) Mount(r chi.Router, ongoing usage.Ongoing) {
	r.Get("/api/activity", func(w http.ResponseWriter, r *http.Request) { a.getActivity(w, r, ongoing) })
	r.Get("/api/wrapped", func(w http.ResponseWriter, r *http.Request) { a.getWrapped(w, r, ongoing) })
}
