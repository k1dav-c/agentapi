// Package pricing turns the tokens a model call used into its cost at the
// model provider's list prices, in USD: the API-equivalent cost, which a
// subscription doesn't charge.
//
// A [Table] maps model IDs to a [Price] per million tokens, with tiers for
// calls with a long input. [Builtin] is the embedded prices.json: Anthropic's
// and OpenAI's list prices as Pi's model registry has them, plus retired
// models and long-context tiers added by hand. [Table.WithFile] adds or
// replaces prices from a --prices file. [Table.Lookup] also finds a model
// pinned to a date or extending a known one, but not across a variant (mini,
// nano, pro). [Price.Cost] prices one call's [Tokens]; Anthropic's one-hour
// cache writes cost twice the input price.
//
// scripts/prices.mjs compares prices.json with Pi's registry, and with
// --write updates it; its header lists the prices added by hand.
//
// Users: lib/sessions prices each call (a model provider's own price, from
// lib/provider, wins when it has one); the agentlog packages use [Tokens].
package pricing
