package activity

import (
	"net/http"
	"reflect"

	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/hub/usage"
)

// WireTypes are the bodies of the activity's routes, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[activityBody](),
	reflect.TypeFor[wrappedBody](),
}

// Activity answers GET /api/activity and GET /api/wrapped from the usage
// history.
type Activity struct {
	usage *usage.Usage
}

// New returns the activity of u.
func New(u *usage.Usage) *Activity { return &Activity{usage: u} }

// Mount adds the activity's routes for signed-in browsers, with the work
// going on as ongoing has it.
func (a *Activity) Mount(r chi.Router, ongoing usage.Ongoing) {
	r.Get("/api/activity", func(w http.ResponseWriter, r *http.Request) { a.getActivity(w, r, ongoing) })
	r.Get("/api/wrapped", func(w http.ResponseWriter, r *http.Request) { a.getWrapped(w, r, ongoing) })
}
