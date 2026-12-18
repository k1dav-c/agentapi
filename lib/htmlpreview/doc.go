// Package htmlpreview turns an HTML file into a page that shows by itself:
// the stylesheets, scripts, images, fonts and media it refers to by
// relative path become data: URLs. The chat shows the page in a sandboxed
// iframe that has no origin of its own, whose requests to Tendyard would
// carry neither the chat's session cookie nor the cookie of a proxy in
// front of it.
//
// [Inline] reads from an fs.FS, which lib/workspacefs roots at the file's
// directory, so nothing outside it is read. A file is inlined only when
// its extension fits its use (a stylesheet must be .css, a script .js),
// up to [MaxAsset] each and [MaxTotal] in all; what it leaves out is
// listed in [Page.Missing]. Each file is read once, and a context that
// ends stops the work. lib/workspacefs (GET /files/preview) is its user.
package htmlpreview
