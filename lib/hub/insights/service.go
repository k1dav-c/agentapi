package insights

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/jsonapi"
)

// WireTypes are the insights' bodies, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[InsightsBody](),
	reflect.TypeFor[InsightsPost](),
	reflect.TypeFor[InsightsSwitch](),
	reflect.TypeFor[InsightsState](),
	reflect.TypeFor[insights.Batch](),
}

// maxPostBody bounds a page's POST /api/insights.
const maxPostBody = 64 << 10

// Ranges are the ranges the card shows, in days.
var Ranges = map[string]int{"7d": 7, "30d": 30, "90d": 90}

// InsightsPost is a page's POST /api/insights, and an instance's POST
// /insights.
type InsightsPost struct {
	Events []insights.Event `json:"events" nullable:"false" maxItems:"200" doc:"The events since the page last sent, each one of the vocabulary's with only the properties it allows."`
}

// InsightsState says whether the hub takes insights: the answer to a
// page's POST and the stream's insights event (at first, after the switch
// moved, and at most every 30 s after new figures).
type InsightsState struct {
	Enabled bool      `json:"enabled" doc:"The hub takes insights; off, pages stop sending them."`
	Time    time.Time `json:"time,omitzero" doc:"When the hub sent the event."`
}

// InsightsSwitch is PUT /api/insights/settings.
type InsightsSwitch struct {
	Enabled bool `json:"enabled" doc:"Take insights (the default), or not: off, the hub and its instances drop them, and pages stop sending."`
}

// InsightsBody is GET /api/insights: the Insights card.
type InsightsBody struct {
	Enabled bool   `json:"enabled" doc:"The hub takes insights."`
	Range   string `json:"range" enum:"7d,30d,90d" doc:"The range asked for."`
	From    string `json:"from" doc:"The first UTC day of the range, YYYY-MM-DD."`
	To      string `json:"to" doc:"The last UTC day of the range."`
	Total   int64  `json:"total" doc:"How many events the pages recorded in the range."`
	// Devices and Framing split the pages' events.
	Devices  InsightsSplit      `json:"devices" doc:"The pages' events by device."`
	Framing  InsightsSplit      `json:"framing" doc:"The chat's events in the hub's frame (framed) or on its own (standalone)."`
	Features []InsightsFeature  `json:"features" nullable:"false" doc:"The pages' features by use, most used first."`
	Unused   []InsightsUnused   `json:"unused" nullable:"false" doc:"The pages' features nobody used in the range, from the vocabulary."`
	Funnels  []InsightsFunnel   `json:"funnels" nullable:"false" doc:"The dialogs opened in the range and how they ended, most opened first."`
	Waits    []InsightsWait     `json:"waits" nullable:"false" doc:"How long approvals, questions and plans waited for an answer, by kind, then by the device that answered."`
	Errors   []InsightsErrorRow `json:"errors" nullable:"false" doc:"The errors the pages showed and the calls that failed, most frequent first (at most 10)."`
	Friction []InsightsFriction `json:"friction" nullable:"false" doc:"What the instances saw of their agents: usage-limit stops, failed turns, errors, restarts, logins and failed updates."`
}

// InsightsSplit is a count by two values and the unknown rest.
type InsightsSplit struct {
	Phone      int64 `json:"phone,omitempty"`
	Desktop    int64 `json:"desktop,omitempty"`
	Framed     int64 `json:"framed,omitempty"`
	Standalone int64 `json:"standalone,omitempty"`
	Unknown    int64 `json:"unknown"`
}

// InsightsFeature is a feature's use.
type InsightsFeature struct {
	Name    string           `json:"name"`
	Surface insights.Surface `json:"surface"`
	Count   int64            `json:"count"`
	Phone   int64            `json:"phone"`
	Desktop int64            `json:"desktop"`
}

// InsightsUnused is a feature nobody used.
type InsightsUnused struct {
	Name    string           `json:"name"`
	Surface insights.Surface `json:"surface"`
}

// InsightsFunnel is a dialog: how often it opened and how it ended.
type InsightsFunnel struct {
	Dialog    string `json:"dialog"`
	Opened    int64  `json:"opened"`
	Done      int64  `json:"done"`
	Cancelled int64  `json:"cancelled"`
	Failed    int64  `json:"failed"`
}

// InsightsWait is how long one kind of request waited.
type InsightsWait struct {
	Kind    string `json:"kind" enum:"approval,question,plan"`
	By      string `json:"by" enum:"all,phone,desktop,unknown" doc:"all, or the device of the chat that answered (unknown: another client, or one that didn't say)."`
	Count   int64  `json:"count"`
	P50MS   int64  `json:"p50_ms"`
	P90MS   int64  `json:"p90_ms"`
	Approve int64  `json:"approve"`
	Deny    int64  `json:"deny"`
	Answer  int64  `json:"answer"`
	Cancel  int64  `json:"cancel" doc:"Withdrawn or expired before an answer."`
}

// InsightsErrorRow is an error and where it happened.
type InsightsErrorRow struct {
	Name    string             `json:"name"`
	Surface insights.Surface   `json:"surface"`
	Variant string             `json:"variant,omitempty"`
	Error   insights.ErrorCode `json:"error,omitempty"`
	Count   int64              `json:"count"`
}

// InsightsFriction is what the instances saw of one kind.
type InsightsFriction struct {
	Name    string             `json:"name"`
	Variant string             `json:"variant,omitempty"`
	Error   insights.ErrorCode `json:"error,omitempty"`
	Count   int64              `json:"count"`
}

// State is the stream's insights event at now.
func (in *Insights) State(now time.Time) InsightsState {
	return InsightsState{Enabled: in.Enabled(), Time: now}
}

// Mount adds the insights' routes for signed-in browsers, at now.
func (in *Insights) Mount(r chi.Router, now func() time.Time) {
	r.Get("/api/insights", func(w http.ResponseWriter, r *http.Request) {
		rangeName := cmp.Or(r.URL.Query().Get("range"), "30d")
		if _, ok := Ranges[rangeName]; !ok {
			jsonapi.WriteStatus(w, http.StatusBadRequest, "range must be 7d, 30d or 90d")
			return
		}
		switch format := r.URL.Query().Get("format"); format {
		case "", "json":
			jsonapi.Write(w, http.StatusOK, in.Summary(rangeName, now()))
		case "csv":
			in.writeCSV(w, rangeName, now())
		default:
			jsonapi.WriteStatus(w, http.StatusBadRequest, "format must be json or csv")
		}
	})
	r.Post("/api/insights", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPostBody))
		if err != nil {
			jsonapi.WriteStatus(w, http.StatusRequestEntityTooLarge, "the body is over 64 KiB")
			return
		}
		var post InsightsPost
		if err := decodeStrict(data, &post); err != nil {
			jsonapi.WriteStatus(w, http.StatusBadRequest, "read the events: "+err.Error())
			return
		}
		if err := insights.ValidateAll(post.Events, insights.SurfaceHub); err != nil {
			jsonapi.WriteStatus(w, http.StatusBadRequest, err.Error())
			return
		}
		jsonapi.Write(w, http.StatusOK, InsightsState{Enabled: in.Record(post.Events, now())})
	})
	r.Put("/api/insights/settings", func(w http.ResponseWriter, r *http.Request) {
		var change InsightsSwitch
		if !jsonapi.Read(w, r, &change) {
			return
		}
		in.SetEnabled(change.Enabled)
		jsonapi.Write(w, http.StatusOK, InsightsState{Enabled: in.Enabled(), Time: now()})
	})
}

// rangeFrom is the first day of rangeName as of now.
func rangeFrom(rangeName string, now time.Time) string {
	return insights.Day(now.Add(-time.Duration(Ranges[rangeName]-1) * 24 * time.Hour))
}

// Summary is the card's body for rangeName as of now.
func (in *Insights) Summary(rangeName string, now time.Time) InsightsBody {
	from := rangeFrom(rangeName, now)
	rows := in.rowsSince(from)
	body := InsightsBody{
		Enabled: in.Enabled(), Range: rangeName, From: from, To: insights.Day(now),
		Features: []InsightsFeature{}, Unused: []InsightsUnused{}, Funnels: []InsightsFunnel{}, Waits: []InsightsWait{},
		Errors: []InsightsErrorRow{}, Friction: []InsightsFriction{},
	}
	type featureKey struct {
		name    string
		surface insights.Surface
	}
	features := map[featureKey]*InsightsFeature{}
	funnels := map[string]*InsightsFunnel{}
	type waitKey struct{ kind, by string }
	waits := map[waitKey]*InsightsWait{}
	waitBuckets := map[waitKey][]int64{}
	type errorKey struct {
		name, variant string
		surface       insights.Surface
		code          insights.ErrorCode
	}
	errs := map[errorKey]int64{}
	type frictionKey struct {
		name, variant string
		code          insights.ErrorCode
	}
	friction := map[frictionKey]int64{}
	for _, r := range rows {
		name := string(r.Name)
		if r.Surface == insights.SurfaceInstance {
			if name == "request.wait" {
				by := cmp.Or(string(r.Device), "unknown")
				for _, key := range []waitKey{{r.Variant, "all"}, {r.Variant, by}} {
					w := waits[key]
					if w == nil {
						w = &InsightsWait{Kind: key.kind, By: key.by}
						waits[key] = w
					}
					w.Count += r.Count
					switch r.Result {
					case insights.ResultApprove:
						w.Approve += r.Count
					case insights.ResultDeny:
						w.Deny += r.Count
					case insights.ResultAnswer:
						w.Answer += r.Count
					case insights.ResultCancel, insights.ResultDone, insights.ResultError:
						w.Cancel += r.Count
					default:
						w.Cancel += r.Count
					}
					if len(r.Buckets) > 0 {
						b := waitBuckets[key]
						if b == nil {
							b = make([]int64, insights.Buckets)
						}
						for i, n := range r.Buckets {
							b[i] += n
						}
						waitBuckets[key] = b
					}
				}
				continue
			}
			if name == "instance.update" || name == "agent_cli.update" {
				if r.Result != insights.ResultError {
					continue
				}
			}
			friction[frictionKey{name, r.Variant, r.Error}] += r.Count
			continue
		}
		body.Total += r.Count
		switch r.Device {
		case insights.DevicePhone:
			body.Devices.Phone += r.Count
		case insights.DeviceDesktop:
			body.Devices.Desktop += r.Count
		default:
			body.Devices.Unknown += r.Count
		}
		if r.Surface == insights.SurfaceChat {
			switch r.Framed {
			case "framed":
				body.Framing.Framed += r.Count
			case "standalone":
				body.Framing.Standalone += r.Count
			default:
				body.Framing.Unknown += r.Count
			}
		}
		if r.Error != "" || r.Result == insights.ResultError {
			errs[errorKey{name, r.Variant, r.Surface, r.Error}] += r.Count
		}
		switch name {
		case "dialog.open", "dialog.end":
			f := funnels[r.Variant]
			if f == nil {
				f = &InsightsFunnel{Dialog: r.Variant}
				funnels[r.Variant] = f
			}
			switch {
			case name == "dialog.open":
				f.Opened += r.Count
			case r.Result == insights.ResultDone:
				f.Done += r.Count
			case r.Result == insights.ResultError:
				f.Failed += r.Count
			default:
				f.Cancelled += r.Count
			}
			continue
		case "error.shown":
			continue
		}
		key := featureKey{name, r.Surface}
		f := features[key]
		if f == nil {
			f = &InsightsFeature{Name: name, Surface: r.Surface}
			features[key] = f
		}
		f.Count += r.Count
		switch r.Device {
		case insights.DevicePhone:
			f.Phone += r.Count
		case insights.DeviceDesktop:
			f.Desktop += r.Count
		}
	}
	for _, f := range features {
		body.Features = append(body.Features, *f)
	}
	slices.SortFunc(body.Features, func(x, y InsightsFeature) int {
		return cmp.Or(cmp.Compare(y.Count, x.Count), strings.Compare(x.Name, y.Name), strings.Compare(string(x.Surface), string(y.Surface)))
	})
	for _, d := range insights.Vocabulary {
		switch d.Name {
		case "dialog.open", "dialog.end", "error.shown":
			continue
		}
		for _, s := range d.Surfaces {
			if s == insights.SurfaceInstance {
				continue
			}
			if _, used := features[featureKey{d.Name, s}]; !used {
				body.Unused = append(body.Unused, InsightsUnused{Name: d.Name, Surface: s})
			}
		}
	}
	for _, f := range funnels {
		body.Funnels = append(body.Funnels, *f)
	}
	slices.SortFunc(body.Funnels, func(x, y InsightsFunnel) int {
		return cmp.Or(cmp.Compare(y.Opened, x.Opened), strings.Compare(x.Dialog, y.Dialog))
	})
	byOrder := map[string]int{"all": 0, "phone": 1, "desktop": 2, "unknown": 3}
	kindOrder := map[string]int{"approval": 0, "question": 1, "plan": 2}
	for key, w := range waits {
		if b := waitBuckets[key]; b != nil {
			w.P50MS = insights.Percentile(b, 0.5)
			w.P90MS = insights.Percentile(b, 0.9)
		}
		body.Waits = append(body.Waits, *w)
	}
	slices.SortFunc(body.Waits, func(x, y InsightsWait) int {
		return cmp.Or(cmp.Compare(kindOrder[x.Kind], kindOrder[y.Kind]), cmp.Compare(byOrder[x.By], byOrder[y.By]))
	})
	for k, n := range errs {
		body.Errors = append(body.Errors, InsightsErrorRow{Name: k.name, Surface: k.surface, Variant: k.variant, Error: k.code, Count: n})
	}
	slices.SortFunc(body.Errors, func(x, y InsightsErrorRow) int {
		return cmp.Or(cmp.Compare(y.Count, x.Count), strings.Compare(x.Name, y.Name), strings.Compare(x.Variant, y.Variant), strings.Compare(string(x.Error), string(y.Error)))
	})
	if len(body.Errors) > 10 {
		body.Errors = body.Errors[:10]
	}
	for k, n := range friction {
		body.Friction = append(body.Friction, InsightsFriction{Name: k.name, Variant: k.variant, Error: k.code, Count: n})
	}
	slices.SortFunc(body.Friction, func(x, y InsightsFriction) int {
		return cmp.Or(cmp.Compare(y.Count, x.Count), strings.Compare(x.Name, y.Name), strings.Compare(x.Variant, y.Variant), strings.Compare(string(x.Error), string(y.Error)))
	})
	return body
}

// writeCSV writes the range's rows as CSV, a row per day, event and
// properties, with the percentiles of those with durations.
func (in *Insights) writeCSV(w http.ResponseWriter, rangeName string, now time.Time) {
	from, to := rangeFrom(rangeName, now), insights.Day(now)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="tendyard-insights-%s-%s.csv"`, from, to))
	out := csv.NewWriter(w)
	_ = out.Write([]string{"date", "event", "surface", "device", "framed", "agent", "result", "variant", "error", "count", "sum_ms", "p50_ms", "p90_ms"})
	for _, r := range in.rowsSince(from) {
		p50, p90 := "", ""
		if len(r.Buckets) > 0 {
			p50 = strconv.FormatInt(insights.Percentile(r.Buckets, 0.5), 10)
			p90 = strconv.FormatInt(insights.Percentile(r.Buckets, 0.9), 10)
		}
		_ = out.Write([]string{
			r.Day, string(r.Name), string(r.Surface), string(r.Device), r.Framed, string(r.Agent), string(r.Result), r.Variant, string(r.Error),
			strconv.FormatInt(r.Count, 10), strconv.FormatInt(r.SumMS, 10), p50, p90,
		})
	}
	out.Flush()
}
