package httpmw

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/afero"

	"github.com/coder/agentapi/internal/version"
)

//go:embed chat/*
var chatStaticFiles embed.FS

// This must be kept in sync with the BASE_PATH in the Makefile.
const magicBasePath = "/magic-base-path-placeholder"

// magicVersion is where the chat's pages say which Tendyard build they are
// (a meta tag, read by chat/src/lib/app-version.ts, which has the same
// string): the program that serves them fills in its version, so a page a
// hub served tells the hub's frames which build it loaded. Only pages and
// other files checked on every load hold it, never the build's assets,
// which a browser keeps for good under the same name.
const magicVersion = "magic-app-version-placeholder"

var versionChars = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,64}$`)

// servedVersion is the version filled into the pages: the program's, or
// none when it holds anything but a version's characters.
func servedVersion() string {
	if versionChars.MatchString(version.Version) {
		return version.Version
	}
	return ""
}

func createModifiedFS(baseFS fs.FS, oldBasePath string, newBasePath string, appVersion string) (afero.Fs, error) {
	ro := afero.FromIOFS{FS: baseFS}
	overlay := afero.NewMemMapFs()
	newFS := afero.NewCopyOnWriteFs(ro, overlay)

	if err := afero.Walk(ro, ".", func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return fmt.Errorf("failed to walk: %w", err)
		}
		if info.IsDir() {
			return nil
		}
		byteContents, err := afero.ReadFile(ro, path)
		if err != nil {
			return fmt.Errorf("failed to read file: %w", err)
		}
		contents := string(byteContents)
		if newBasePath == "/" {
			contents = strings.ReplaceAll(contents, oldBasePath+"/", newBasePath)
		}
		contents = strings.ReplaceAll(contents, oldBasePath, newBasePath)
		contents = strings.ReplaceAll(contents, magicVersion, appVersion)
		if err := afero.WriteFile(overlay, path, []byte(contents), 0o644); err != nil {
			return fmt.Errorf("failed to write file: %w", err)
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("afero.Walk: %w", err)
	}

	return newFS, nil
}

// FileServerWithIndexFallback creates a file server that serves the given filesystem
// and falls back to index.html for any path that doesn't match a file.
// Every answer has a Content-Security-Policy (csp.go); allowedOrigins
// (--allowed-origins) may frame the chat.
func FileServerWithIndexFallback(chatBasePath string, allowedOrigins []string) http.Handler {
	subFS, err := fs.Sub(chatStaticFiles, "chat")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, fmt.Sprintf("failed to get subfs: %s", err), http.StatusInternalServerError)
		})
	}
	return chatFileServer(subFS, chatBasePath, allowedOrigins)
}

// chatFileServer is FileServerWithIndexFallback of the chat's files in
// subFS.
func chatFileServer(subFS fs.FS, chatBasePath string, allowedOrigins []string) http.Handler {
	modified, err := createModifiedFS(subFS, magicBasePath, chatBasePath, servedVersion())
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, fmt.Sprintf("failed to create modified fs: %s", err), http.StatusInternalServerError)
		})
	}
	policies, err := newChatPolicies(modified, allowedOrigins)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, fmt.Sprintf("failed to read the chat's pages: %s", err), http.StatusInternalServerError)
		})
	}
	chatFS := afero.NewHttpFs(modified)
	fileServer := http.FileServer(chatFS.Dir("."))
	isChatDirEmpty := false
	if _, err := chatFS.Open("index.html"); err != nil {
		isChatDirEmpty = true
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isChatDirEmpty {
			http.Error(w,
				"Looks like you're running an agentapi build without the chat UI. To rebuild the binary with the UI files embedded, run `make build`.",
				http.StatusNotFound)
			return
		}
		path := r.URL.Path
		trimmedPath := strings.TrimPrefix(path, "/")
		if trimmedPath == "" {
			trimmedPath = "index.html"
		}

		// Try to serve the file directly
		f, err := chatFS.Open(trimmedPath)
		if err == nil {
			defer func() {
				_ = f.Close()
			}()
			// The build's assets are named by their content: a new build
			// names them anew, so a browser keeps them for good. Pages are
			// checked every time.
			w.Header().Set("Content-Security-Policy", policies.of(trimmedPath))
			if strings.HasPrefix(trimmedPath, "_next/static/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		// If file doesn't exist, serve 404.html for any path
		if os.IsNotExist(err) {
			// Not for a build's file: a page of an earlier build asks for
			// one this build doesn't have, and would run the 404 page as a
			// script. Told it is missing, the page reloads
			// (chat/src/lib/load-part.ts).
			if strings.HasPrefix(trimmedPath, "_next/") {
				w.Header().Set("Content-Security-Policy", policies.of(trimmedPath))
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "This build of the chat has no such file.", http.StatusNotFound)
				return
			}
			r2 := new(http.Request)
			*r2 = *r
			r2.URL.Path = "/404.html"
			w.Header().Set("Content-Security-Policy", policies.of("404.html"))
			fileServer.ServeHTTP(w, r2)
			return
		}

		// For other errors, return the error as is
		http.Error(w, fmt.Sprintf("failed to serve file: %s", err), http.StatusInternalServerError)
	})
}
