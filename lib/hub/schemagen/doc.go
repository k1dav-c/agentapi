// Command schemagen writes the hub's schema (hub.Schema) to the file it is
// given. The go:generate line in lib/hub/schema.go runs it as
//
//	go run ./schemagen hub-schema.json
//
// and make gen runs go generate. TestHubSchema in lib/hub fails until the
// result is committed; bun run gen:api in chat/ turns it into
// chat/src/lib/hub-schema.ts.
package main
