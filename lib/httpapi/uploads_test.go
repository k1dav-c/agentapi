package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/httpapi"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/logctx"
)

// uploadForPreview posts a file to /upload and returns the stored path.
func uploadForPreview(t *testing.T, base, name string, content []byte) string {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", name)
	require.NoError(t, err)
	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	resp, err := http.Post(base+"/upload", writer.FormDataContentType(), &buf)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var body struct {
		FilePath string `json:"filePath"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	require.NotEmpty(t, body.FilePath)
	return body.FilePath
}

// previewURL is the GET /uploads URL for a stored upload path.
func previewURL(base, stored string) string {
	return base + "/uploads/" + filepath.Base(filepath.Dir(stored)) + "/" + filepath.Base(stored)
}

func TestServeUpload(t *testing.T) {
	t.Parallel()
	ctx := logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv, err := httpapi.NewServer(ctx, httpapi.ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"*"},
	})
	require.NoError(t, err)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var pngBytes bytes.Buffer
	require.NoError(t, png.Encode(&pngBytes, img))

	t.Run("serves an uploaded image", func(t *testing.T) {
		t.Parallel()
		stored := uploadForPreview(t, ts.URL, "screenshot 1.png", pngBytes.Bytes())
		resp, err := http.Get(previewURL(ts.URL, stored))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "image/png", resp.Header.Get("Content-Type"))
		assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
		assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "sandbox")
		got, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, pngBytes.Bytes(), got)
	})

	t.Run("the content decides, not the name", func(t *testing.T) {
		t.Parallel()
		for name, content := range map[string]string{
			"evil.png":  "<html><script>alert(1)</script></html>",
			"logo.svg":  `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
			"notes.txt": "just text",
		} {
			stored := uploadForPreview(t, ts.URL, name, []byte(content))
			resp, err := http.Get(previewURL(ts.URL, stored))
			require.NoError(t, err)
			_ = resp.Body.Close()
			assert.Equal(t, http.StatusUnsupportedMediaType, resp.StatusCode, name)
		}
	})

	t.Run("only files in the upload directory", func(t *testing.T) {
		t.Parallel()
		stored := uploadForPreview(t, ts.URL, "a.png", pngBytes.Bytes())
		checksum := filepath.Base(filepath.Dir(stored))

		// A symlink in the upload directory that points outside it.
		secret := filepath.Join(t.TempDir(), "secret.png")
		require.NoError(t, os.WriteFile(secret, pngBytes.Bytes(), 0o600))
		require.NoError(t, os.Symlink(secret, filepath.Join(filepath.Dir(stored), "link.png")))

		for _, path := range []string{
			"/uploads/" + checksum + "/link.png",
			"/uploads/" + checksum + "/..%2F..%2Fetc%2Fpasswd",
			"/uploads/../" + checksum + "/a.png",
			"/uploads/not-a-checksum/a.png",
			"/uploads/" + checksum + "/missing.png",
			"/uploads/" + checksum + "/",
		} {
			resp, err := http.Get(ts.URL + path)
			require.NoError(t, err)
			_ = resp.Body.Close()
			assert.NotEqual(t, http.StatusOK, resp.StatusCode, path)
			assert.False(t, strings.HasPrefix(resp.Header.Get("Content-Type"), "image/"), path)
		}
	})
}

// A file whose name names no file is refused; control characters are
// dropped from the name.
func TestUploadNames(t *testing.T) {
	t.Parallel()
	ctx := logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv, err := httpapi.NewServer(ctx, httpapi.ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"*"},
	})
	require.NoError(t, err)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	post := func(name string) (int, string) {
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		part, err := writer.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {`form-data; name="file"; filename="` + name + `"`},
			"Content-Type":        {"application/octet-stream"},
		})
		require.NoError(t, err)
		_, err = part.Write([]byte("x"))
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		resp, err := http.Post(ts.URL+"/upload", writer.FormDataContentType(), &buf)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		var body struct {
			FilePath string `json:"filePath"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body.FilePath
	}
	for _, name := range []string{".", ".."} {
		status, _ := post(name)
		assert.Equal(t, http.StatusBadRequest, status, name)
	}
	status, stored := post("a\tb.txt")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "ab.txt", filepath.Base(stored))
}

func TestServer_UploadFiles(t *testing.T) {
	t.Parallel()
	ctx := logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(os.Stdout, nil)))
	srv, err := httpapi.NewServer(ctx, httpapi.ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		Port:           0,
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"*"},
	})
	require.NoError(t, err)
	tsServer := httptest.NewServer(srv.Handler())
	t.Cleanup(tsServer.Close)

	cases := []struct {
		name               string
		filename           string
		fileContent        string
		expectedStatusCode int
		expectFilePath     bool
	}{
		{
			name:               "upload jpeg file",
			filename:           "test.jpeg",
			fileContent:        "Hello, world!",
			expectedStatusCode: http.StatusOK,
			expectFilePath:     true,
		},
		{
			name:               "upload empty file",
			filename:           "empty.txt",
			fileContent:        "",
			expectedStatusCode: http.StatusOK,
			expectFilePath:     true,
		},
		{
			name:               "upload binary file",
			filename:           "test.bin",
			fileContent:        "\x00\x01\x02\x03\xFF",
			expectedStatusCode: http.StatusOK,
			expectFilePath:     true,
		},
		{
			name:               "upload file with special characters in name",
			filename:           "test file (1).txt",
			fileContent:        "content",
			expectedStatusCode: http.StatusOK,
			expectFilePath:     true,
		},
		{
			name:               "upload file with absolute path filename",
			filename:           "/tmp/absolute-path-file.txt",
			fileContent:        "absolute path content",
			expectedStatusCode: http.StatusOK,
			expectFilePath:     true,
		},
		{
			name:               "upload file with relative path filename",
			filename:           "../relative-path-file.txt",
			fileContent:        "relative path content",
			expectedStatusCode: http.StatusOK,
			expectFilePath:     true,
		},
		{
			name:               "upload file with nested relative path",
			filename:           "nested/path/file.txt",
			fileContent:        "nested content",
			expectedStatusCode: http.StatusOK,
			expectFilePath:     true,
		},
		{
			name:               "upload file with backslash path separators",
			filename:           "windows\\style\\path.txt",
			fileContent:        "windows path content",
			expectedStatusCode: http.StatusOK,
			expectFilePath:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Create a buffer to write our multipart form data
			var buf bytes.Buffer
			writer := multipart.NewWriter(&buf)

			// Add the file field
			part, err := writer.CreateFormFile("file", tc.filename)
			require.NoError(t, err)
			_, err = part.Write([]byte(tc.fileContent))
			require.NoError(t, err)

			// Close the writer to finalize the form
			err = writer.Close()
			require.NoError(t, err)

			// Create the request
			req, err := http.NewRequest("POST", tsServer.URL+"/upload", &buf)
			require.NoError(t, err)
			req.Header.Set("Content-Type", writer.FormDataContentType())

			// Send the request
			client := &http.Client{}
			resp, err := client.Do(req)
			require.NoError(t, err)
			t.Cleanup(func() {
				_ = resp.Body.Close()
			})

			// Check status code
			require.Equal(t, tc.expectedStatusCode, resp.StatusCode,
				"expected status code %d, got %d", tc.expectedStatusCode, resp.StatusCode)

			if tc.expectedStatusCode == http.StatusOK {
				// Parse response body
				body, err := io.ReadAll(resp.Body)
				require.NoError(t, err)

				var uploadResp struct {
					Ok       bool   `json:"ok"`
					FilePath string `json:"filePath"`
				}
				err = json.Unmarshal(body, &uploadResp)
				require.NoError(t, err)

				// Verify response
				require.True(t, uploadResp.Ok, "expected ok to be true")

				if tc.expectFilePath {
					require.NotEmpty(t, uploadResp.FilePath, "expected file path to be non-empty")

					// Verify file was actually saved
					savedContent, err := os.ReadFile(uploadResp.FilePath)
					require.NoError(t, err)
					require.Equal(t, tc.fileContent, string(savedContent), "file content should match")

					// Verify filename is preserved in the path (only the base filename for security)
					expectedFilename := filepath.Base(tc.filename)
					if expectedFilename == "" {
						expectedFilename = "uploaded_file"
					}
					require.Contains(t, uploadResp.FilePath, expectedFilename, "file path should contain filename")

					// Clean up the uploaded file
					t.Cleanup(func() {
						_ = os.Remove(uploadResp.FilePath)
					})
				}
			}
		})
	}
}

// uploadLimit is the largest file POST /upload takes.
const uploadLimit = 100 << 20

func TestServer_UploadFiles_Errors(t *testing.T) {
	t.Parallel()
	ctx := logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(os.Stdout, nil)))
	srv, err := httpapi.NewServer(ctx, httpapi.ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		Port:           0,
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"*"},
	})
	require.NoError(t, err)
	tsServer := httptest.NewServer(srv.Handler())
	t.Cleanup(tsServer.Close)

	t.Run("missing file field", func(t *testing.T) {
		t.Parallel()

		// Create multipart form without file field
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		err := writer.WriteField("notfile", "value")
		require.NoError(t, err)
		err = writer.Close()
		require.NoError(t, err)

		req, err := http.NewRequest("POST", tsServer.URL+"/upload", &buf)
		require.NoError(t, err)
		req.Header.Set("Content-Type", writer.FormDataContentType())

		client := &http.Client{}
		resp, err := client.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = resp.Body.Close()
		})

		require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	})

	t.Run("invalid content type", func(t *testing.T) {
		t.Parallel()

		req, err := http.NewRequest("POST", tsServer.URL+"/upload", strings.NewReader("not multipart"))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")

		client := &http.Client{}
		resp, err := client.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = resp.Body.Close()
		})

		require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	})

	t.Run("file size exactly at the limit", func(t *testing.T) {
		t.Parallel()

		// Exactly the largest file it takes
		fileContent := make([]byte, uploadLimit)
		for i := range fileContent {
			fileContent[i] = byte(i % 256)
		}

		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		part, err := writer.CreateFormFile("file", "10mb-file.bin")
		require.NoError(t, err)
		_, err = part.Write(fileContent)
		require.NoError(t, err)
		err = writer.Close()
		require.NoError(t, err)

		req, err := http.NewRequest("POST", tsServer.URL+"/upload", &buf)
		require.NoError(t, err)
		req.Header.Set("Content-Type", writer.FormDataContentType())

		client := &http.Client{}
		resp, err := client.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = resp.Body.Close()
		})

		require.Equal(t, http.StatusOK, resp.StatusCode)

		// Parse response to get file path for cleanup
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		var uploadResp struct {
			Ok       bool   `json:"ok"`
			FilePath string `json:"filePath"`
		}
		err = json.Unmarshal(body, &uploadResp)
		require.NoError(t, err)
		require.True(t, uploadResp.Ok)

		// Clean up the uploaded file
		t.Cleanup(func() {
			_ = os.Remove(uploadResp.FilePath)
		})
	})

	t.Run("file size exceeds the limit", func(t *testing.T) {
		t.Parallel()

		// One byte more than it takes
		fileContent := make([]byte, uploadLimit+1)
		for i := range fileContent {
			fileContent[i] = byte(i % 256)
		}

		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		part, err := writer.CreateFormFile("file", "large-file.bin")
		require.NoError(t, err)
		_, err = part.Write(fileContent)
		require.NoError(t, err)
		err = writer.Close()
		require.NoError(t, err)

		req, err := http.NewRequest("POST", tsServer.URL+"/upload", &buf)
		require.NoError(t, err)
		req.Header.Set("Content-Type", writer.FormDataContentType())

		client := &http.Client{}
		resp, err := client.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = resp.Body.Close()
		})

		require.Equal(t, http.StatusBadRequest, resp.StatusCode)

		// Verify error message
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Contains(t, string(body), "file size exceeds 100MB limit")
	})
}

// uploadFile posts content as the form's file to /upload and returns the
// response's status.
func uploadFile(t *testing.T, url string, content []byte) int {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", "notes.txt")
	require.NoError(t, err)
	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	resp, err := http.Post(url+"/upload", writer.FormDataContentType(), &buf)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// Uploads at once, as the chat sends a message's attachments: huma used
// to change the operation shared by the requests on each one (a data race
// the race detector reports), and to add a parameter to the schema.
func TestServer_UploadsDontChangeTheSchema(t *testing.T) {
	t.Parallel()
	ctx := logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv, err := httpapi.NewServer(ctx, httpapi.ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"*"},
		UploadDir:      t.TempDir(),
	})
	require.NoError(t, err)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	before := srv.GetOpenAPI()

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.Equal(t, http.StatusOK, uploadFile(t, ts.URL, []byte(fmt.Sprint("file ", i))))
		}()
	}
	wg.Wait()

	assert.Equal(t, before, srv.GetOpenAPI())
	resp, err := http.Get(ts.URL + "/openapi.json")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var doc struct {
		Paths map[string]map[string]struct {
			Parameters []any `json:"parameters"`
		} `json:"paths"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&doc))
	assert.Empty(t, doc.Paths["/upload"]["post"].Parameters)
}

// The parts of an upload too large for memory go to temporary files, which
// are removed once the upload is stored.
func TestServer_UploadLeavesNoTemporaryFiles(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	ctx := logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv, err := httpapi.NewServer(ctx, httpapi.ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"*"},
		UploadDir:      t.TempDir(),
	})
	require.NoError(t, err)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	require.Equal(t, http.StatusOK, uploadFile(t, ts.URL, make([]byte, 1<<20)))
	left, err := filepath.Glob(filepath.Join(tmp, "multipart-*"))
	require.NoError(t, err)
	assert.Empty(t, left)
}

// A body far larger than the limit is refused as too large (huma's 413)
// without being parsed into temporary files.
func TestServer_UploadTooLarge(t *testing.T) {
	t.Parallel()
	ctx := logctx.WithLogger(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv, err := httpapi.NewServer(ctx, httpapi.ServerConfig{
		AgentType:      instanceapi.AgentTypeClaude,
		ChatBasePath:   "/chat",
		AllowedHosts:   []string{"*"},
		AllowedOrigins: []string{"*"},
		UploadDir:      t.TempDir(),
	})
	require.NoError(t, err)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	assert.Equal(t, http.StatusRequestEntityTooLarge, uploadFile(t, ts.URL, make([]byte, uploadLimit+2<<20)))
}
