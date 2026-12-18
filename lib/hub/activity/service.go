package activity

import (
	"net/http"
	"reflect"
	"time"

	"github.com/go-chi/chi/v5"
)

// WireTypes are the bodies of the activity's routes, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[activityBody](),
	reflect.TypeFor[wrappedBody](),
}

// Ongoing is the hub's clock now and since when each instance at work
// works, by its ID.
type Ongoing func() (time.Time, map[string]time.Time)

// Mount adds the activity's routes for signed-in browsers, with the work
// going on as ongoing has it.
func (a *Activity) Mount(r chi.Router, ongoing Ongoing) {
	r.Get("/api/activity", func(w http.ResponseWriter, r *http.Request) { a.getActivity(w, r, ongoing) })
	r.Get("/api/wrapped", func(w http.ResponseWriter, r *http.Request) { a.getWrapped(w, r, ongoing) })
}
