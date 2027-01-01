package hub

//go:generate go run ./schemagen hub-schema.json

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/github"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/hub/activity"
	"github.com/coder/agentapi/lib/hub/fleetdrift"
	hubinsights "github.com/coder/agentapi/lib/hub/insights"
	"github.com/coder/agentapi/lib/hub/limits"
	"github.com/coder/agentapi/lib/hub/logins"
	"github.com/coder/agentapi/lib/hub/machinekeys"
	"github.com/coder/agentapi/lib/hub/orgreport"
	"github.com/coder/agentapi/lib/hub/providers"
	"github.com/coder/agentapi/lib/hub/repos"
	hubtasks "github.com/coder/agentapi/lib/hub/tasks"
	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/orgstats"
	"github.com/coder/agentapi/lib/orgstats/collector"
	"github.com/coder/agentapi/lib/webpush"
)

// The hub's API isn't huma's (it serves it with chi), so openapi.json
// doesn't have it: Schema describes what the hub and its page send each
// other, for the page's types (chat/src/lib/hub-schema.ts, from
// hub-schema.json, which make gen writes and TestHubSchema checks).

// summaryRef stands for an instance's summary in the hub's schema: the
// page reads it with the AgentAPI's own types (openapi.json), so the
// hub's schema doesn't have them twice.
type summaryRef struct{}

func (summaryRef) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{
		Type:                 huma.TypeObject,
		Description:          "The instance's latest summary: SummaryBody of the AgentAPI's schema (openapi.json).",
		AdditionalProperties: true,
	}
}

// wireTypes are the bodies of the hub's API and the data of its events;
// its subpackages' (providers.WireTypes, activity.WireTypes, limits.WireTypes) keep their own names.
var wireTypes = slices.Concat([]reflect.Type{
	reflect.TypeFor[hubEvents](),
	reflect.TypeFor[instanceList](),
	reflect.TypeFor[Instance](),
	reflect.TypeFor[favoritesBody](),
	reflect.TypeFor[instanceChange](),
	reflect.TypeFor[addInstanceBody](),
	reflect.TypeFor[pinsBody](),
	reflect.TypeFor[pinsConflict](),
	reflect.TypeFor[forgetBody](),
	reflect.TypeFor[sessionBody](),
	reflect.TypeFor[signInBody](),
	reflect.TypeFor[signOutBody](),
	reflect.TypeFor[revokeSessionsBody](),
	reflect.TypeFor[joinInfo](),
	reflect.TypeFor[pushInfo](),
	reflect.TypeFor[pushSubscribeBody](),
	reflect.TypeFor[pushEndpointBody](),
	reflect.TypeFor[pushDevice](),
	reflect.TypeFor[pushDevicesBody](),
	reflect.TypeFor[pushPrefsChange](),
	reflect.TypeFor[jsonapi.ErrorBody](),
	// The issue dispatch's (lib/dispatch), named Dispatch*, Launcher* and
	// GitHub* by the package they come from (schemaNamer).
	reflect.TypeFor[dispatch.Request](),
	reflect.TypeFor[dispatch.Response](),
	reflect.TypeFor[dispatch.HostsBody](),
	reflect.TypeFor[dispatch.JobsBody](),
	reflect.TypeFor[dispatch.ClearJobsRequest](),
	reflect.TypeFor[dispatch.ClearJobsBody](),
	reflect.TypeFor[dispatch.GitHubStatus](),
	reflect.TypeFor[dispatch.ReposBody](),
	reflect.TypeFor[dispatch.IssuesBody](),
	reflect.TypeFor[dispatch.CreateIssueRequest](),
	reflect.TypeFor[dispatch.CreateIssueResponse](),
}, providers.WireTypes, activity.WireTypes, usage.WireTypes, limits.WireTypes, logins.WireTypes, fleetdrift.WireTypes, machinekeys.WireTypes, hubinsights.WireTypes, hubtasks.WireTypes, repos.WireTypes, orgreport.WireTypes, collector.WireTypes)

// schemaPrefixes name the types of the dispatch's packages, and Web
// Push's, apart from the hub's, whose names they share (hostapi.JobInfo
// and dispatch.Job's) or would say too little alone (webpush.Keys).
var schemaPrefixes = map[string]string{
	reflect.TypeFor[dispatch.Job]().PkgPath():    "Dispatch",
	reflect.TypeFor[hostapi.JobInfo]().PkgPath(): "Launcher",
	reflect.TypeFor[github.Issue]().PkgPath():    "GitHub",
	reflect.TypeFor[webpush.Keys]().PkgPath():    "WebPush",
	reflect.TypeFor[orgstats.Day]().PkgPath():    "OrgStats",
}

// schemaNamer is huma's namer, with the prefix of the type's package.
func schemaNamer(t reflect.Type, hint string) string {
	name := huma.DefaultSchemaNamer(t, hint)
	base := t
	for base.Kind() == reflect.Pointer || base.Kind() == reflect.Slice || base.Kind() == reflect.Array || base.Kind() == reflect.Map {
		base = base.Elem()
	}
	if prefix, ok := schemaPrefixes[base.PkgPath()]; ok && base.Name() != "" {
		return prefix + name
	}
	return name
}

// hubLimits are the limits of what the hub takes, which the page shows
// and checks before it sends: numbers, and the oldest instance release it
// supports.
var hubLimits = []struct {
	name  string
	value any
	doc   string
}{
	{"max_favorites", maxFavorites, "The most favorites the hub keeps."},
	{"max_favorite_title", maxFavoriteTitle, "The longest favorite title, in characters."},
	{"max_favorite_text", maxFavoriteText, "The longest favorite text, in characters."},
	{"max_favorite_id", maxFavoriteID, "The longest favorite ID."},
	{"max_providers", providers.MaxProviders, "The most model providers the hub keeps."},
	{"max_logins", logins.MaxLogins, "The most login tokens the hub keeps."},
	{"max_login_name", logins.MaxName, "The longest name of a login token, in characters."},
	{"max_group_name", maxGroupName, "The longest group name, in characters."},
	{"min_instance_version", instanceapi.MinSupportedVersion, "The oldest Tendyard release the hub supports on an instance; the page marks an older one unsupported."},
}

// limitsSchema is HubLimits: each limit a constant.
func limitsSchema() *huma.Schema {
	schema := &huma.Schema{
		Type:                 huma.TypeObject,
		Description:          "The limits of what the hub takes; the page's generated types have their values (hubLimits).",
		Properties:           map[string]*huma.Schema{},
		AdditionalProperties: false,
	}
	for _, limit := range hubLimits {
		schema.Required = append(schema.Required, limit.name)
		kind := huma.TypeInteger
		if _, ok := limit.value.(string); ok {
			kind = huma.TypeString
		}
		schema.Properties[limit.name] = &huma.Schema{Type: kind, Description: limit.doc, Extensions: map[string]any{"const": limit.value}}
	}
	return schema
}

// vocabularySchema is InsightsVocabulary: the insights' events with their
// surfaces and the properties each allows (lib/insights.Vocabulary), as
// its x-vocabulary, so the pages type what they send from it.
func vocabularySchema() *huma.Schema {
	type entry struct {
		Surfaces []insights.Surface `json:"surfaces"`
		Results  []insights.Result  `json:"results"`
		Variants []string           `json:"variants"`
		Errors   bool               `json:"errors"`
		Duration bool               `json:"duration"`
	}
	events := map[string]entry{}
	for _, d := range insights.Vocabulary {
		events[d.Name] = entry{
			Surfaces: d.Surfaces, Results: append([]insights.Result{}, d.Results...), Variants: append([]string{}, d.Variants...),
			Errors: d.Errors, Duration: d.Duration,
		}
	}
	return &huma.Schema{
		Type:        huma.TypeObject,
		Description: "The insights' vocabulary (lib/insights.Vocabulary): each event's surfaces, results, variants, and whether it takes an error code or a duration. The page's generated types have it (insightsVocabulary).",
		Extensions:  map[string]any{"x-vocabulary": events},
	}
}

// Schema is the hub's schema: an OpenAPI document with the wire types in
// its components and no paths.
func Schema() ([]byte, error) {
	registry := huma.NewMapRegistry("#/components/schemas/", schemaNamer)
	registry.RegisterTypeAlias(reflect.TypeFor[instanceapi.SummaryBody](), reflect.TypeFor[summaryRef]())
	for _, t := range wireTypes {
		registry.Schema(t, true, "")
	}
	registry.Map()["HubLimits"] = limitsSchema()
	registry.Map()["InsightsVocabulary"] = vocabularySchema()
	doc := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "AgentAPI hub",
			"version":     "1",
			"description": "What agentapi hub serve and its page send each other: the bodies of its API and the data of its events (HubEvents, by event name). Generated by make gen from lib/hub; the API's routes are in docs/hub.md.",
		},
		"paths":      map[string]any{},
		"components": map[string]any{"schemas": registry.Map()},
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(doc); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
