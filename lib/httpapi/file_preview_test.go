package httpapi

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/htmlpreview"
	"github.com/coder/agentapi/lib/workspacefs"
)

// pngHeader starts every PNG file.
const pngHeader = "\x89PNG\r\n\x1a\n"

func TestFilePreview(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "site", "index.html"), `<!doctype html><link rel="stylesheet" href="style.css"><img src="logo.png"><script src="../secret.js"></script>`)
	writeFile(t, filepath.Join(dir, "site", "style.css"), "body { color: red }")
	writeFile(t, filepath.Join(dir, "site", "logo.png"), pngHeader)
	writeFile(t, filepath.Join(dir, "notes.txt"), "notes")
	writeFile(t, filepath.Join(dir, "big.html"), strings.Repeat("x", workspacefs.MaxPreviewPage+1))
	outside := filepath.Join(t.TempDir(), "secret.js")
	writeFile(t, outside, "secret")
	// A symlink in the working directory can't lead the preview out of it.
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "secret.js")))
	s := &fileAPI{cwd: dir}
	get := func(path string) (*FilePreviewResponse, error) {
		return s.getFilePreview(t.Context(), &FilePathQuery{Path: path})
	}

	resp, err := get("site/index.html")
	require.NoError(t, err)
	assert.Equal(t, "site/index.html", resp.Body.Relative)
	assert.Contains(t, resp.Body.HTML, `href="data:text/css;charset=utf-8;base64,`+base64.StdEncoding.EncodeToString([]byte("body { color: red }"))+`"`)
	assert.Contains(t, resp.Body.HTML, `src="data:image/png;base64,`+base64.StdEncoding.EncodeToString([]byte(pngHeader))+`"`)
	assert.Equal(t, []htmlpreview.Missing{{Ref: "../secret.js", Reason: "can't be read"}}, resp.Body.Missing)
	assert.NotContains(t, resp.Body.HTML, base64.StdEncoding.EncodeToString([]byte("secret")))

	for path, status := range map[string]int{
		"notes.txt":         400,
		"big.html":          400,
		"missing.html":      404,
		"../x.html":         403,
		"/etc/x.html":       403,
		"site/":             400,
		"site/index.html/x": 400,
	} {
		_, err := get(path)
		require.Error(t, err, path)
		assert.Equal(t, status, statusOf(t, err), path)
	}
}

func TestFileImage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "img", "logo.png"), pngHeader+"rest")
	writeFile(t, filepath.Join(dir, "img", "fake.png"), "<script>alert(1)</script>")
	writeFile(t, filepath.Join(dir, "img", "icon.svg"), `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	writeFile(t, filepath.Join(dir, "page.html"), "<h1>hi</h1>")
	outside := filepath.Join(t.TempDir(), "secret.png")
	writeFile(t, outside, pngHeader)
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "link.png")))
	s := &fileAPI{cwd: dir}
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.serveFileImage(rec, httptest.NewRequest(http.MethodGet, "/files/image?path="+url.QueryEscape(path), nil))
		return rec
	}

	rec := get("img/logo.png")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, pngHeader+"rest", rec.Body.String())
	assert.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "sandbox")
	assert.NotEmpty(t, rec.Header().Get("Last-Modified"))

	// SVG is served in a sandbox where its script doesn't run.
	rec = get(filepath.Join(dir, "img", "icon.svg"))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "image/svg+xml", rec.Header().Get("Content-Type"))
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "default-src 'none'")

	for path, status := range map[string]int{
		"img/fake.png": http.StatusUnsupportedMediaType,
		"page.html":    http.StatusUnsupportedMediaType,
		"img":          http.StatusBadRequest,
		"":             http.StatusBadRequest,
		"missing.png":  http.StatusNotFound,
		"../x.png":     http.StatusForbidden,
		"/etc/x.png":   http.StatusForbidden,
		"link.png":     http.StatusForbidden,
	} {
		assert.Equal(t, status, get(path).Code, path)
	}
	// An image in the temporary directory, by its absolute path.
	assert.Equal(t, http.StatusOK, get(outside).Code)
}

func TestFilePDF(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pdf := "%PDF-1.7\n" + strings.Repeat("x", 100) + "\n%%EOF\n"
	writeFile(t, filepath.Join(dir, "docs", "spec.pdf"), pdf)
	// Readers allow bytes before the header.
	writeFile(t, filepath.Join(dir, "docs", "late.pdf"), "\xef\xbb\xbf"+pdf)
	writeFile(t, filepath.Join(dir, "docs", "fake.pdf"), "<script>alert(1)</script>")
	writeFile(t, filepath.Join(dir, "docs", "empty.pdf"), "")
	writeFile(t, filepath.Join(dir, "docs", "far.pdf"), strings.Repeat(" ", 2048)+pdf)
	big, err := os.Create(filepath.Join(dir, "big.pdf"))
	require.NoError(t, err)
	_, err = big.WriteString(pdf)
	require.NoError(t, err)
	require.NoError(t, big.Truncate(maxPDFBytes+1))
	require.NoError(t, big.Close())
	outside := filepath.Join(t.TempDir(), "secret.pdf")
	writeFile(t, outside, pdf)
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "link.pdf")))
	s := &fileAPI{cwd: dir}
	get := func(path string, header ...string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/files/pdf?path="+url.QueryEscape(path), nil)
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		s.serveFilePDF(rec, req)
		return rec
	}

	rec := get("docs/spec.pdf")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, pdf, rec.Body.String())
	assert.Equal(t, "application/pdf", rec.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "sandbox")
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "default-src 'none'")
	assert.NotEmpty(t, rec.Header().Get("Last-Modified"))
	assert.Equal(t, "bytes", rec.Header().Get("Accept-Ranges"))

	// A range, as pdf.js may ask.
	rec = get("docs/spec.pdf", "Range", "bytes=0-7")
	require.Equal(t, http.StatusPartialContent, rec.Code)
	assert.Equal(t, "%PDF-1.7", rec.Body.String())

	assert.Equal(t, http.StatusOK, get("docs/late.pdf").Code)
	// A PDF in the temporary directory, by its absolute path.
	assert.Equal(t, http.StatusOK, get(outside).Code)

	for path, status := range map[string]int{
		"docs/fake.pdf":  http.StatusUnsupportedMediaType,
		"docs/empty.pdf": http.StatusUnsupportedMediaType,
		"docs/far.pdf":   http.StatusUnsupportedMediaType,
		"big.pdf":        http.StatusRequestEntityTooLarge,
		"docs":           http.StatusBadRequest,
		"":               http.StatusBadRequest,
		"missing.pdf":    http.StatusNotFound,
		"../x.pdf":       http.StatusForbidden,
		"/etc/x.pdf":     http.StatusForbidden,
		"link.pdf":       http.StatusForbidden,
	} {
		assert.Equal(t, status, get(path).Code, path)
	}
}
