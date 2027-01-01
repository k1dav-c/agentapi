package orgstats

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var now = time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)

const good = `{"version":1,"days":[{"day":"2027-01-04",
"usage":[{"agent":"claude","model":"claude-opus-5-6","usd":1.5,"input":1,"output":2,"cache_write":3,"cache_read":4}],
"work":[{"agent":"claude","seconds":60}],
"tasks":[{"agent":"claude","completed":1,"failed":0,"limited":0,"handed_out":1}],
"features":[{"name":"file.open","surface":"chat","device":"phone","variant":"image","count":3},{"name":"of.a.newer.hub","surface":"hub","count":1}]}]}`

func TestDecode(t *testing.T) {
	report, err := Decode(strings.NewReader(good), now)
	require.NoError(t, err)
	assert.Len(t, report.Days[0].Features, 1, "an event it doesn't know is left out")

	for name, change := range map[string][2]string{
		"an unknown field":      {`"day":"2027-01-04"`, `"day":"2027-01-04","project":"acme/web"`},
		"another version":       {`"version":1`, `"version":2`},
		"a negative figure":     {`"input":1`, `"input":-1`},
		"a day that isn't one":  {`2027-01-04`, `yesterday`},
		"a day yet to come":     {`2027-01-04`, `2027-02-04`},
		"more after the report": {`"count":1}]}]}`, `"count":1}]}]}{}`},
	} {
		t.Run(name, func(t *testing.T) {
			bad := strings.Replace(good, change[0], change[1], 1)
			require.NotEqual(t, good, bad)
			_, err := Decode(strings.NewReader(bad), now)
			assert.Error(t, err)
		})
	}
}

// Text in the place of a name never gets through.
func TestDecodeDropsText(t *testing.T) {
	for from, text := range map[string]string{`claude-opus-5-6`: "acme internal", `"work":[{"agent":"claude`: `"work":[{"agent":"my agent`, `"tasks":[{"agent":"claude`: `"tasks":[{"agent":"acme`} {
		report, err := Decode(strings.NewReader(strings.Replace(good, from, text, 1)), now)
		require.NoError(t, err)
		data, err := json.Marshal(report)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "acme")
		assert.NotContains(t, string(data), "my agent")
	}
	report, err := Decode(strings.NewReader(strings.Replace(good, `"variant":"image"`, `"variant":"secret plan.md"`, 1)), now)
	require.NoError(t, err)
	assert.Empty(t, report.Days[0].Features)
}

func TestModelName(t *testing.T) {
	for model, want := range map[string]string{
		"claude-opus-5-6": "claude-opus-5-6", "gpt-6.3-astra": "gpt-6.3-astra", "gemini-3-pro": "gemini-3-pro", "": "",
		"acme-internal": "other", "claude-opus for acme": "other", "anthropic/claude-opus-5-6": "other",
	} {
		assert.Equal(t, want, ModelName(model), model)
	}
}

// Every field a report has is listed here, on purpose: one more is
// something more that leaves the person's hub, so the page's words
// (chat/src/components/hub/org-settings.tsx) and docs/stats.md say it too.
func TestReportHasOnlyTheseFields(t *testing.T) {
	var fields []string
	var walk func(reflect.Type, string)
	walk = func(typ reflect.Type, at string) {
		for typ.Kind() == reflect.Slice {
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct {
			fields = append(fields, at)
			return
		}
		for i := range typ.NumField() {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			walk(typ.Field(i).Type, strings.TrimPrefix(at+"."+name, "."))
		}
	}
	walk(reflect.TypeFor[Day](), "")
	assert.Equal(t, []string{
		"day",
		"usage.agent", "usage.model", "usage.usd", "usage.input", "usage.output", "usage.cache_write", "usage.cache_read",
		"work.agent", "work.seconds",
		"tasks.agent", "tasks.completed", "tasks.failed", "tasks.limited", "tasks.handed_out",
		"features.name", "features.surface", "features.device", "features.agent", "features.result", "features.variant", "features.error", "features.count",
	}, fields)
}

func TestSort(t *testing.T) {
	day := Day{Work: []Work{{Agent: "pi"}, {Agent: "claude"}}}
	day.Sort()
	data, err := json.Marshal(day.Work)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"agent":"claude","seconds":0},{"agent":"pi","seconds":0}]`, string(data))
}
