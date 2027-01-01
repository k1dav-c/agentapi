// Package httpmw holds the HTTP middleware and handlers that the server
// (lib/httpapi) and the hub (lib/hub) share: the Host and cross-origin
// checks, gzip, and the file server of the embedded chat UI.
//
// [HostAuthorization] checks the Host header against --allowed-hosts,
// ignoring the port; an IP address always passes, since DNS rebinding needs
// a name. [ParseAllowedHosts], [ParseAllowedOrigins] and [ParseBindAddress]
// check the flags. [CrossOriginProtection] refuses a request that changes
// something (any method but GET, HEAD and OPTIONS) from a page of an origin
// not in --allowed-origins; "*" trusts none. A WebSocket upgrade is checked
// as a request that changes something. [Compress] gzips text, JSON and the
// event streams.
//
// [FileServerWithIndexFallback] serves the chat embedded from chat/ (`make
// embed` copies the build there), with the build's base-path placeholder
// and version replaced at startup. A path it doesn't have is the chat's 404
// page, but a build's file (_next/) is a plain 404: a page left open over
// an update asks for the last build's. Every answer carries a
// Content-Security-Policy (csp.go): each page's lists the hashes of its
// inline scripts, worked out from the pages as served, and frame-ancestors
// comes from --allowed-origins. The HTML preview's frame,
// preview-frame.html, gets a sandbox policy of its own, which must match
// PREVIEW_CSP in chat/src/lib/file-preview.ts.
//
// lib/httpapi and lib/hub use all of it; cmd/server, cmd/hub and cmd/host
// parse their flags with it. The package imports only internal/version, so
// the hub doesn't build the server.
package httpmw
