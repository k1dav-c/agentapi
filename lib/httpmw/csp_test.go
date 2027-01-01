package httpmw

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func hashOf(script string) string {
	sum := sha256.Sum256([]byte(script))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// get serves path from handler and returns the answer.
func get(t *testing.T, handler http.Handler, path string) *http.Response {
	t.Helper()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w.Result()
}

// cspDirectives splits a policy into its directives, by name.
func cspDirectives(policy string) map[string]string {
	out := map[string]string{}
	for _, d := range strings.Split(policy, ";") {
		name, value, _ := strings.Cut(strings.TrimSpace(d), " ")
		out[name] = value
	}
	return out
}

// Each page's policy runs its inline scripts as served, once the base path
// is filled in, and no other; other files and the 404 page have one too.
func TestChatCSP(t *testing.T) {
	t.Parallel()
	page := `<!DOCTYPE html><html><head><script src="` + magicBasePath + `/_next/a.js" async=""></script>` +
		`<script>self.__next_f.push([1,"` + magicBasePath + `/x"])</script></head>` +
		`<body><script id="data" type="application/json">{"a":1}</script><SCRIPT>
two()
</SCRIPT></body></html>`
	files := fstest.MapFS{
		"index.html":         {Data: []byte(page)},
		"hub/index.html":     {Data: []byte(`<script>hub()</script>`)},
		"404.html":           {Data: []byte(`<script>missing()</script>`)},
		"preview-frame.html": {Data: []byte(`<script>preview()</script>`)},
		"_next/a.js":         {Data: []byte(`a()`)},
	}
	handler := chatFileServer(files, "/chat", []string{"https://coder.example.com", "http://localhost:3000"})

	resp := get(t, handler, "/")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	policy := cspDirectives(resp.Header.Get("Content-Security-Policy"))
	assert.Equal(t, "'self' "+hashOf(`self.__next_f.push([1,"/chat/x"])`)+" "+hashOf(`{"a":1}`)+" "+hashOf("\ntwo()\n"), policy["script-src"])
	assert.NotContains(t, policy["script-src"], "unsafe-inline")
	assert.Equal(t, "'self'", policy["default-src"])
	assert.Equal(t, "'self' data: blob: https: http:", policy["img-src"], "remote images in Markdown")
	assert.Equal(t, "'self'", policy["connect-src"])
	assert.Equal(t, "'self' https://coder.example.com http://localhost:3000", policy["frame-ancestors"])
	assert.Equal(t, "'none'", policy["base-uri"])
	assert.Equal(t, "'none'", policy["object-src"])

	hub := cspDirectives(get(t, handler, "/hub/").Header.Get("Content-Security-Policy"))
	assert.Equal(t, "'self' "+hashOf("hub()"), hub["script-src"])
	missing := get(t, handler, "/nope")
	assert.Equal(t, http.StatusOK, missing.StatusCode)
	assert.Equal(t, "'self' "+hashOf("missing()"), cspDirectives(missing.Header.Get("Content-Security-Policy"))["script-src"])
	assert.Equal(t, "'self'", cspDirectives(get(t, handler, "/_next/a.js").Header.Get("Content-Security-Policy"))["script-src"])

	preview := get(t, handler, "/preview-frame.html").Header.Get("Content-Security-Policy")
	assert.True(t, strings.HasPrefix(preview, "sandbox allow-scripts allow-forms allow-modals;"), preview)
	assert.Contains(t, preview, "connect-src 'none'")
	assert.Contains(t, preview, "'unsafe-inline'")
}

// A page of an earlier build asks for that build's files: they are
// missing, not the 404 page as a script.
func TestMissingBuildFile(t *testing.T) {
	t.Parallel()
	handler := chatFileServer(fstest.MapFS{
		"index.html":                 {Data: []byte(`<p>chat</p>`)},
		"404.html":                   {Data: []byte(`<p>missing</p>`)},
		"_next/static/chunks/new.js": {Data: []byte(`a()`)},
	}, "/chat", nil)
	gone := get(t, handler, "/_next/static/chunks/old.js")
	assert.Equal(t, http.StatusNotFound, gone.StatusCode)
	assert.Equal(t, "no-store", gone.Header.Get("Cache-Control"))
	assert.Contains(t, gone.Header.Get("Content-Type"), "text/plain")
	assert.NotEmpty(t, gone.Header.Get("Content-Security-Policy"))
	kept := get(t, handler, "/_next/static/chunks/new.js")
	assert.Equal(t, http.StatusOK, kept.StatusCode)
	assert.Contains(t, kept.Header.Get("Cache-Control"), "immutable")
}

func TestFrameAncestors(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "'self'", frameAncestors(nil))
	assert.Equal(t, "*", frameAncestors([]string{"https://a.example", "*"}))
	assert.Equal(t, "'self' https://*.example.com", frameAncestors([]string{"https://*.example.com/", "bad; script-src *"}))
}

// The chat embedded in this build: every inline script of every page has
// its hash in the page's policy.
func TestEmbeddedChatCSP(t *testing.T) {
	t.Parallel()
	sub, err := fs.Sub(chatStaticFiles, "chat")
	require.NoError(t, err)
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		t.Skip("the chat isn't built (make embed)")
	}
	handler := FileServerWithIndexFallback("/chat", nil)
	script := regexp.MustCompile(`(?s)<script(\s[^>]*)?>(.*?)</script>`)
	pages := 0
	require.NoError(t, fs.WalkDir(sub, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(name, ".html") || name == previewFrame {
			return err
		}
		pages++
		// The file server answers a directory's index.html at the directory.
		resp := get(t, handler, "/"+strings.TrimSuffix(name, "index.html"))
		require.Equal(t, http.StatusOK, resp.StatusCode, name)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		policy := cspDirectives(resp.Header.Get("Content-Security-Policy"))["script-src"]
		inline := 0
		for _, m := range script.FindAllStringSubmatch(string(body), -1) {
			if strings.Contains(m[1], "src=") {
				continue
			}
			inline++
			assert.Contains(t, policy, hashOf(m[2]), "an inline script of %s", name)
		}
		assert.NotZero(t, inline, name)
		return nil
	}))
	assert.NotZero(t, pages)
}

// A page says which build it is: the program's version goes where the
// build left its placeholder, and the page's policy hashes the script as
// served.
func TestChatVersion(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"index.html": {Data: []byte(`<meta name="tendyard-version" content="` + magicVersion + `"/><script>self.__next_f.push([1,"` + magicVersion + `"])</script>`)},
	}
	resp := get(t, chatFileServer(files, "/chat", nil), "/")
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NotContains(t, string(body), magicVersion)
	assert.Contains(t, string(body), `content="`+servedVersion()+`"`)
	assert.Contains(t, cspDirectives(resp.Header.Get("Content-Security-Policy"))["script-src"], hashOf(`self.__next_f.push([1,"`+servedVersion()+`"])`))
}
