package orgstats

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"time"

	"github.com/coder/agentapi/lib/insights"
)

const (
	// Version is the version of Report.
	Version = 1
	// Path is the collector's route a hub reports to, with its person's
	// key as the bearer token: GET says whose it is (Identity), PUT takes a
	// Report and DELETE erases what the person reported.
	Path = "/api/report"
	// KeyPrefix starts a person's key, and JoinPath is the path of the
	// link that carries one: <collector>/join#<key>.
	KeyPrefix = "tds_"
	JoinPath  = "/join"
	// MaxDays is how many days a report has at most, and MaxRows how many
	// rows each list of a day.
	MaxDays = 31
	MaxRows = 5000
	// MaxBody bounds a report's JSON.
	MaxBody = 16 << 20

	maxCount = 1_000_000_000_000
	maxUSD   = 1_000_000
	daySecs  = 24 * 60 * 60
	// maxAgents is how many agents a day's work may add up to.
	maxAgents = 10_000
)

// Identity is GET Path: who the key's reports count for. The organization
// named both; the hub shows them before it sends anything.
type Identity struct {
	Organization string `json:"organization"`
	Person       string `json:"person"`
}

// Report is PUT Path: some days of a person's hub, each in place of what
// the collector had of that day.
type Report struct {
	Version int   `json:"version"`
	Days    []Day `json:"days" nullable:"false" maxItems:"31"`
}

// Day is everything a hub reports of a UTC day: numbers, each under an
// agent type, a model or an event of the insights' vocabulary. It has no
// field for text, and nothing in it names a project, a repository, a
// file, a machine or an account.
type Day struct {
	Day      string    `json:"day" doc:"The UTC day, YYYY-MM-DD."`
	Usage    []Usage   `json:"usage" nullable:"false" doc:"The agents' spend, by agent type and model."`
	Work     []Work    `json:"work" nullable:"false" doc:"How long the agents worked, by agent type."`
	Tasks    []Tasks   `json:"tasks" nullable:"false" doc:"The tasks that ended, by agent type."`
	Features []Feature `json:"features" nullable:"false" doc:"What the hub's insights counted."`
}

// Usage is what the agents of a type spent on a model.
type Usage struct {
	Agent      insights.Agent `json:"agent"`
	Model      string         `json:"model" doc:"The model, when it is one of the agents' makers'; other for any other, whose name may say something of yours; empty when unknown."`
	USD        float64        `json:"usd" doc:"API-equivalent cost in USD, at list prices."`
	Input      int64          `json:"input"`
	Output     int64          `json:"output"`
	CacheWrite int64          `json:"cache_write"`
	CacheRead  int64          `json:"cache_read"`
}

// Work is how long the agents of a type worked, each one's time added up.
type Work struct {
	Agent   insights.Agent `json:"agent"`
	Seconds int64          `json:"seconds"`
}

// Tasks are how many tasks of an agent type ended, and how.
type Tasks struct {
	Agent     insights.Agent `json:"agent"`
	Completed int64          `json:"completed"`
	Failed    int64          `json:"failed"`
	Limited   int64          `json:"limited" doc:"Stopped by a usage limit."`
	HandedOut int64          `json:"handed_out" doc:"Of them all, those handed out from the hub's page."`
}

// Feature is how often an event of the insights' vocabulary happened.
type Feature struct {
	Name    insights.EventName `json:"name"`
	Surface insights.Surface   `json:"surface"`
	Device  insights.Device    `json:"device,omitempty"`
	Agent   insights.Agent     `json:"agent,omitempty"`
	Result  insights.Result    `json:"result,omitempty"`
	Variant string             `json:"variant,omitempty"`
	Error   insights.ErrorCode `json:"error,omitempty"`
	Count   int64              `json:"count"`
}

func (f Feature) valid() bool {
	e := insights.Event{Name: f.Name, Device: f.Device, Agent: f.Agent, Result: f.Result, Variant: f.Variant, Error: f.Error}
	return f.Count > 0 && f.Count <= maxCount && e.Validate(f.Surface) == nil
}

// ModelOther stands for a model whose name isn't reported.
const ModelOther = "other"

// makers are the names of the agents' makers' models.
var makers = regexp.MustCompile(`^(claude|gpt|codex|gemini|o[0-9])[a-z0-9.\-]{0,60}$`)

// ModelName is how a model is reported: its name when it is one of the
// agents' makers', empty when unknown, else ModelOther. A model of a
// provider the user set up may be named after a company or a project.
func ModelName(model string) string {
	if model == "" || makers.MatchString(model) {
		return model
	}
	return ModelOther
}

// AgentName is how an agent type is reported: custom for one the
// vocabulary doesn't have.
func AgentName(agent string) insights.Agent {
	if slices.Contains(insights.AgentValues, insights.Agent(agent)) {
		return insights.Agent(agent)
	}
	return "custom"
}

// Decode reads a report and checks it whole: an unknown field or a figure
// out of range refuses it. A name that isn't of its list, as a newer hub may
// send, never gets through: an agent counts as custom, a model as
// ModelOther, and an event of the insights is left out.
func Decode(r io.Reader, now time.Time) (Report, error) {
	var report Report
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&report); err != nil {
		return Report{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return Report{}, fmt.Errorf("more than one report")
	}
	if report.Version != Version {
		return Report{}, fmt.Errorf("version %d: this collector reads %d", report.Version, Version)
	}
	if len(report.Days) > MaxDays {
		return Report{}, fmt.Errorf("at most %d days at once", MaxDays)
	}
	for i := range report.Days {
		if err := report.Days[i].check(now); err != nil {
			return Report{}, fmt.Errorf("day %d: %w", i, err)
		}
		report.Days[i].rename()
		report.Days[i].Features = slices.DeleteFunc(report.Days[i].Features, func(f Feature) bool { return !f.valid() })
	}
	return report, nil
}

func (d *Day) rename() {
	for i := range d.Usage {
		d.Usage[i].Agent, d.Usage[i].Model = AgentName(string(d.Usage[i].Agent)), ModelName(d.Usage[i].Model)
	}
	for i := range d.Work {
		d.Work[i].Agent = AgentName(string(d.Work[i].Agent))
	}
	for i := range d.Tasks {
		d.Tasks[i].Agent = AgentName(string(d.Tasks[i].Agent))
	}
}

func (d Day) check(now time.Time) error {
	day, err := time.Parse(time.DateOnly, d.Day)
	if err != nil || day.Format(time.DateOnly) != d.Day {
		return fmt.Errorf("day isn't a date, YYYY-MM-DD")
	}
	if day.After(now.Add(24 * time.Hour)) {
		return fmt.Errorf("%s is yet to come", d.Day)
	}
	if max(len(d.Usage), len(d.Work), len(d.Tasks), len(d.Features)) > MaxRows {
		return fmt.Errorf("%s: over %d rows", d.Day, MaxRows)
	}
	count := func(ns ...int64) bool {
		return !slices.ContainsFunc(ns, func(n int64) bool { return n < 0 || n > maxCount })
	}
	for _, u := range d.Usage {
		if math.IsNaN(u.USD) || u.USD < 0 || u.USD > maxUSD || !count(u.Input, u.Output, u.CacheWrite, u.CacheRead) {
			return fmt.Errorf("%s: usage out of range", d.Day)
		}
	}
	for _, w := range d.Work {
		if w.Seconds < 0 || w.Seconds > daySecs*maxAgents {
			return fmt.Errorf("%s: work out of range", d.Day)
		}
	}
	for _, t := range d.Tasks {
		if !count(t.Completed, t.Failed, t.Limited, t.HandedOut) {
			return fmt.Errorf("%s: tasks out of range", d.Day)
		}
	}
	return nil
}

// Sort puts the day's rows in order, so the same figures are the same
// JSON.
func (d *Day) Sort() {
	slices.SortFunc(d.Usage, func(a, b Usage) int { return cmp.Or(cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Model, b.Model)) })
	slices.SortFunc(d.Work, func(a, b Work) int { return cmp.Compare(a.Agent, b.Agent) })
	slices.SortFunc(d.Tasks, func(a, b Tasks) int { return cmp.Compare(a.Agent, b.Agent) })
	slices.SortFunc(d.Features, func(a, b Feature) int {
		return cmp.Or(cmp.Compare(a.Surface, b.Surface), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Device, b.Device), cmp.Compare(a.Agent, b.Agent),
			cmp.Compare(a.Result, b.Result), cmp.Compare(a.Variant, b.Variant), cmp.Compare(a.Error, b.Error))
	})
}
