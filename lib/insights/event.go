package insights

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// MaxDuration is the longest duration_ms an event may carry: a request
// may wait over a weekend, not longer.
const MaxDuration = 7 * 24 * time.Hour

// MaxEventsPerPost is how many events a page sends at most in one POST.
const MaxEventsPerPost = 200

// Event is one thing a page (or the instance) recorded: its name and the
// small properties the vocabulary allows it. Nothing else: never a
// prompt, a message, a file's name or path, a repository, a title, an
// address or a token. The server refuses any other name or property.
type Event struct {
	Name       EventName `json:"name" doc:"The event, one of the vocabulary's (lib/insights.Vocabulary)."`
	Device     Device    `json:"device,omitempty" doc:"phone or desktop, by the page's width and pointer."`
	Framed     *bool     `json:"framed,omitempty" doc:"The chat ran in the hub's frame (true) or on its own (false)."`
	Agent      Agent     `json:"agent,omitempty" doc:"The agent type it is about."`
	Result     Result    `json:"result,omitempty" doc:"How it ended, where the event has one."`
	Variant    string    `json:"variant,omitempty" maxLength:"32" doc:"Which kind, one of the values the event allows."`
	Error      ErrorCode `json:"error,omitempty" doc:"A short code for the error, where the event has one."`
	DurationMS *int64    `json:"duration_ms,omitempty" minimum:"0" doc:"How long it took, in milliseconds, where the event has one."`
}

// Validate reports whether e is an event of the vocabulary from surface,
// with only the properties its definition allows, and says why not.
func (e Event) Validate(surface Surface) error {
	def, ok := byName[string(e.Name)]
	if !ok {
		return fmt.Errorf("unknown event %q", e.Name)
	}
	if !slices.Contains(def.Surfaces, surface) {
		return fmt.Errorf("the event %s isn't sent from the %s", e.Name, surface)
	}
	if e.Device != "" && !slices.Contains(DeviceValues, e.Device) {
		return fmt.Errorf("%s: unknown device %q", e.Name, e.Device)
	}
	if e.Agent != "" && !slices.Contains(AgentValues, e.Agent) {
		return fmt.Errorf("%s: unknown agent %q", e.Name, e.Agent)
	}
	if e.Result != "" && !slices.Contains(def.Results, e.Result) {
		return fmt.Errorf("%s takes no result %q", e.Name, e.Result)
	}
	if e.Variant != "" && !slices.Contains(def.Variants, e.Variant) {
		return fmt.Errorf("%s takes no variant %q", e.Name, e.Variant)
	}
	if e.Error != "" && (!def.Errors || !slices.Contains(ErrorCodeValues, e.Error)) {
		return fmt.Errorf("%s takes no error %q", e.Name, e.Error)
	}
	if e.DurationMS != nil {
		if !def.Duration {
			return fmt.Errorf("%s takes no duration", e.Name)
		}
		if *e.DurationMS < 0 || *e.DurationMS > MaxDuration.Milliseconds() {
			return fmt.Errorf("%s: duration_ms out of range", e.Name)
		}
	}
	return nil
}

// ValidateAll checks events sent from surface in one request.
func ValidateAll(events []Event, surface Surface) error {
	if len(events) > MaxEventsPerPost {
		return fmt.Errorf("at most %d events at once", MaxEventsPerPost)
	}
	var errs []error
	for i, e := range events {
		if err := e.Validate(surface); err != nil {
			errs = append(errs, fmt.Errorf("event %d: %w", i, err))
		}
	}
	return errors.Join(errs...)
}
