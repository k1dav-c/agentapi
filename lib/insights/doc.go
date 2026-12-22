// Package insights is the vocabulary of Tendyard's in-product insights,
// and their counting: which features the chat and the hub's page are used
// for, and where users get stuck. It knows no user: an event is a name and
// a few small enums, never text.
//
// [Vocabulary] is the one source of truth: each event's name, the
// surfaces it comes from (the chat, the hub's page, or the instance
// itself), and the properties it may carry besides device (phone or
// desktop) and framed (the chat in the hub's frame): a result, a variant
// from its own list, an error code ([ErrorCode]), the agent type, a
// duration. [Event.Validate] refuses any other name, property or value, so
// no prompt, message, file name, path, repository, title, address or token
// can pass. make gen exports the names ([EventName], an enum in
// openapi.json and lib/hub/hub-schema.json) and the whole vocabulary
// (hub-schema.json's InsightsVocabulary, chat/src/lib/hub-schema.ts's
// insightsVocabulary), so the pages' track() is typed from it.
//
// Events are counted, not kept: a [Row] is a UTC day, an event and its
// properties ([Key]), with a count and, for an event with a duration, the
// durations' sum and their buckets ([BucketBounds]), from which
// [Percentile] reads p50 and p90. An [Aggregator] counts them on an
// instance between two batches ([Batch], the data of
// instanceapi.EventInsightsBatch, which the hub answers with a
// [BatchAnswer]); lib/hub/insights keeps them on the hub.
//
// It is a leaf: it imports only lib/util of this repository. lib/httpapi
// (POST /insights, the instance's own events), lib/hub and lib/hub/insights
// use it.
package insights
