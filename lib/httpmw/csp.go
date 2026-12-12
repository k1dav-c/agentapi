package httpmw

import (
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/afero"
)

// previewFrame is the page the file viewer's HTML preview runs in: a
// static page of the chat that writes the previewed file into itself.
// It has a policy of its own (previewCSP): an iframe's srcdoc would
// inherit the chat's, which runs no inline script but its own.
const previewFrame = "preview-frame.html"

// inlineScript matches a <script> element and its text. Next's static
// export writes its inline scripts as <script>...</script>: their text
// is raw, as the browser hashes it.
var inlineScript = regexp.MustCompile(`(?is)<script(\s[^>]*)?>(.*?)</script\s*>`)

// srcAttribute matches a src attribute among a <script>'s attributes.
var srcAttribute = regexp.MustCompile(`(?i)(^|\s)src\s*=`)

// inlineScriptHashes returns the CSP hash sources ('sha256-…') of the
// inline scripts of an HTML page, in order, each once.
func inlineScriptHashes(html string) []string {
	var hashes []string
	for _, m := range inlineScript.FindAllStringSubmatch(html, -1) {
		if srcAttribute.MatchString(m[1]) {
			continue
		}
		sum := sha256.Sum256([]byte(m[2]))
		hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		if !slices.Contains(hashes, hash) {
			hashes = append(hashes, hash)
		}
	}
	return hashes
}

// frameAncestors is the frame-ancestors source list for allowedOrigins:
// the chat's own origin, and the origins allowed to use the server from
// a browser (--allowed-origins), which may embed it (Coder's Tasks page
// frames /chat/embed from the dashboard's origin). "*" lets any page
// frame it.
func frameAncestors(allowedOrigins []string) string {
	sources := []string{"'self'"}
	for _, origin := range allowedOrigins {
		origin = strings.TrimSpace(origin)
		switch {
		case origin == "":
		case origin == "*":
			return "*"
		case !strings.ContainsAny(origin, " ;,'"):
			sources = append(sources, strings.TrimSuffix(origin, "/"))
		}
	}
	return strings.Join(sources, " ")
}

// pageCSP is the policy of a page of the chat whose inline scripts have
// hashes. A script of a page's own (an XSS) runs only if it is one of
// those; the rest:
//   - style-src 'unsafe-inline': React and Radix set style attributes,
//     sonner and Mermaid add <style> elements.
//   - img-src https: http:: a message's Markdown shows remote images.
//   - connect-src 'self': the API, its event streams and the terminal's
//     WebSocket ('self' matches ws: and wss: of the same host).
//   - worker-src 'self': the hub's service worker (Web Push).
//   - frame-src 'self': the hub's chat frames and the HTML preview frame.
func pageCSP(hashes []string, ancestors string) string {
	script := "script-src 'self'"
	if len(hashes) > 0 {
		script += " " + strings.Join(hashes, " ")
	}
	return strings.Join([]string{
		"default-src 'self'",
		script,
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob: https: http:",
		"font-src 'self' data:",
		"connect-src 'self'",
		"worker-src 'self'",
		"manifest-src 'self'",
		"frame-src 'self'",
		"child-src 'self'",
		"frame-ancestors " + ancestors,
		"base-uri 'none'",
		"form-action 'self'",
		"object-src 'none'",
	}, "; ")
}

// previewCSP is the policy of the HTML preview's frame, which matches
// chat/src/lib/file-preview.ts's PREVIEW_CSP: a sandbox without an origin,
// where the previewed page's scripts, styles and assets (inlined, or from
// anywhere) load and run as the page has them, but it can't fetch,
// connect or submit a form. It can still load a remote image or script,
// which carries a URL out.
func previewCSP(ancestors string) string {
	return "sandbox allow-scripts allow-forms allow-modals; " +
		"default-src * data: blob: 'unsafe-inline' 'unsafe-eval'; connect-src 'none'; form-action 'none'; base-uri 'none'; " +
		"frame-ancestors " + ancestors
}

// chatPolicies are the policies of the chat's files, by path.
type chatPolicies struct {
	pages map[string]string
	// other is the policy of everything else (scripts, styles, images,
	// the service worker), a page's without inline scripts.
	other string
}

// newChatPolicies works out each HTML page's policy from the pages the
// server serves, after the base path is filled in, which changes their
// inline scripts: so the hashes are of what the browser gets, whatever
// --chat-base-path is, and can't go stale with a build.
func newChatPolicies(chatFS afero.Fs, allowedOrigins []string) (chatPolicies, error) {
	ancestors := frameAncestors(allowedOrigins)
	policies := chatPolicies{pages: map[string]string{}, other: pageCSP(nil, ancestors)}
	err := afero.Walk(chatFS, ".", func(name string, info fs.FileInfo, err error) error {
		if err != nil || info.IsDir() || path.Ext(name) != ".html" {
			return err
		}
		name = strings.TrimPrefix(path.Clean("/"+name), "/")
		if name == previewFrame {
			policies.pages[name] = previewCSP(ancestors)
			return nil
		}
		content, err := afero.ReadFile(chatFS, name)
		if err != nil {
			return err
		}
		policies.pages[name] = pageCSP(inlineScriptHashes(string(content)), ancestors)
		return nil
	})
	return policies, err
}

// of is the policy of the file at name (relative, as served), or of the
// directory's index.html.
func (p chatPolicies) of(name string) string {
	name = strings.TrimPrefix(path.Clean("/"+name), "/")
	if policy, ok := p.pages[name]; ok {
		return policy
	}
	if policy, ok := p.pages[path.Join(name, "index.html")]; ok {
		return policy
	}
	return p.other
}
