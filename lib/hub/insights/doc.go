// Package insights is the hub's record of the insights its pages and
// instances recorded (lib/insights): counts by UTC day, event and its
// properties, with the durations' sum and buckets, kept 90 days, and the
// switch that turns them off. It serves GET /api/insights (the Insights
// card's summary for 7, 30 or 90 days, or every row as CSV), POST
// /api/insights (the hub's page's events) and PUT /api/insights/settings
// (the switch).
//
// [Insights.Ingest] takes an instance's insights.batch, which lib/hub
// reads from a signed webhook event ([DecodeBatch] refuses a field,
// event, property or surface outside the vocabulary: an instance speaks
// only for its chat and itself), and [Insights.Record] the page's events.
// Both report whether the insights are on; off, they take nothing, and
// the answer tells the instance and the page to stop. Days past 90 go at
// start and in [Insights.Maintain] (the hub's upkeep).
//
// The rows live in the hub's database (lib/hubdb, insights_days; the
// switch is the meta row insights_enabled): [Insights] is a hubdb.Part,
// written about two seconds after a change, only the rows that changed. It
// keeps them in memory too, at most 200,000, and its lock guards all of
// its state. [Insights.Notify] tells lib/hub of a change, for the
// browsers' insights event; the function runs under the lock and must not
// block. [WireTypes] lists its bodies for the hub's schema.
package insights
