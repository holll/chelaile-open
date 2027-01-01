package webui

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

const entry = "<!doctype html><title>Transit</title>"

func buildFiles() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                   {Data: []byte(entry)},
		"assets/index-DKOxbGN-.js":     {Data: []byte("export{};")},
		"assets/index-i7STGwsP.css":    {Data: []byte("body{}")},
		"assets/plain-file.js":         {Data: []byte("export{};")},
		"assets/help-X1234567.html":    {Data: []byte("<!doctype html><title>Help</title>")},
		"assets/sw-X1234567.js":        {Data: []byte("self.skipWaiting();")},
		"index-DKOxbGN-.js":            {Data: []byte("export{};")},
		"sw.js":                        {Data: []byte("self.skipWaiting();")},
		"worker.mjs":                   {Data: []byte("export{};")},
		"manifest.webmanifest":         {Data: []byte(`{"name":"Transit"}`)},
		"icons/bus stop.svg":           {Data: []byte("<svg/>")},
		"icons/nested/index.html":      {Data: []byte("<!doctype html>")},
		".hidden":                      {Data: []byte("hidden")},
		"assets/.private/payload.js":   {Data: []byte("hidden")},
		"assets/index-DKOxbGN-.js.map": {Data: []byte("{}")},
		"assets/file.MAP":              {Data: []byte("{}")},
	}
}

func makeHandler(t *testing.T, build fs.FS) http.Handler {
	t.Helper()
	h, err := New(build)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func request(h http.Handler, method, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, target, nil))
	return w
}

func TestNewRequiresRootIndex(t *testing.T) {
	for name, files := range map[string]fs.FS{
		"nil":          nil,
		"nested index": fstest.MapFS{"dist/index.html": {Data: []byte(entry)}},
		"directory":    fstest.MapFS{"index.html": {Mode: fs.ModeDir}},
	} {
		t.Run(name, func(t *testing.T) {
			h, err := New(files)
			if h != nil || err == nil || !strings.Contains(err.Error(), "webui:") {
				t.Fatalf("New returned handler=%v, err=%v", h != nil, err)
			}
		})
	}
}

func TestServeAssets(t *testing.T) {
	h := makeHandler(t, buildFiles())
	for _, tt := range []struct{ url, body, contentType, cache string }{
		{"/", entry, "text/html; charset=utf-8", "no-cache"},
		{"/index.html", entry, "text/html; charset=utf-8", "no-cache"},
		{"/assets/index-DKOxbGN-.js?v=ignored", "export{};", "text/javascript; charset=utf-8", "no-cache"},
		{"/assets/index-i7STGwsP.css", "body{}", "text/css; charset=utf-8", "no-cache"},
		{"/assets/plain-file.js", "export{};", "text/javascript; charset=utf-8", "no-cache"},
		{"/assets/help-X1234567.html", "<!doctype html><title>Help</title>", "text/html; charset=utf-8", "no-cache"},
		{"/assets/sw-X1234567.js", "self.skipWaiting();", "text/javascript; charset=utf-8", "no-cache"},
		{"/index-DKOxbGN-.js", "export{};", "text/javascript; charset=utf-8", "no-cache"},
		{"/sw.js", "self.skipWaiting();", "text/javascript; charset=utf-8", "no-cache"},
		{"/worker.mjs", "export{};", "text/javascript; charset=utf-8", "no-cache"},
		{"/manifest.webmanifest", `{"name":"Transit"}`, "application/manifest+json", "no-cache"},
		{"/icons/bus%20stop.svg", "<svg/>", "image/svg+xml", "no-cache"},
	} {
		t.Run(tt.url, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				w := request(h, method, tt.url)
				wantBody := tt.body
				if method == http.MethodHead {
					wantBody = ""
				}
				if w.Code != http.StatusOK || w.Body.String() != wantBody {
					t.Errorf("%s: status=%d, body=%q", method, w.Code, w.Body.String())
				}
				for name, want := range map[string]string{
					"Content-Type": tt.contentType, "Cache-Control": tt.cache,
					"Content-Length": strconv.Itoa(len(tt.body)), "X-Content-Type-Options": "nosniff",
				} {
					if got := w.Header().Get(name); got != want {
						t.Errorf("%s %s=%q, want %q", method, name, got, want)
					}
				}
			}
		})
	}
}

func TestServiceWorkerTracksShellOnly(t *testing.T) {
	const template = `const cache = "chelaile-shell-__CHELAILE_SHELL_VERSION__"; const files = ["__CHELAILE_SHELL_FILES__"];`
	files := fstest.MapFS{
		"index.html":           {Data: []byte(entry)},
		"app/main.js":          {Data: []byte("import './views/page.js';")},
		"app/views/page.js":    {Data: []byte("export const page = 'first';")},
		"app/styles.css":       {Data: []byte("body{}")},
		"vendor/ui.js":         {Data: []byte("export {};")},
		"icons/maskable.png":   {Data: []byte("test icon")},
		"manifest.webmanifest": {Data: []byte(`{"name":"Transit"}`)},
		"sw.js":                {Data: []byte(template)},
		"api/cities.js":        {Data: []byte("not part of the shell")},
		"vendor/LICENSE.txt":   {Data: []byte("test license")},
	}
	load := func() string {
		t.Helper()
		w := request(makeHandler(t, files), http.MethodGet, "/sw.js")
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("worker status=%d, headers=%v", w.Code, w.Header())
		}
		return w.Body.String()
	}
	first := load()
	for _, name := range []string{"/index.html", "/app/main.js", "/app/styles.css", "/app/views/page.js", "/vendor/ui.js", "/icons/maskable.png", "/manifest.webmanifest"} {
		if !strings.Contains(first, strconv.Quote(name)) {
			t.Errorf("worker manifest is missing %s", name)
		}
	}
	for _, name := range []string{"__CHELAILE_SHELL_", "/sw.js", "/api/cities.js", "/vendor/LICENSE.txt"} {
		if strings.Contains(first, name) {
			t.Errorf("worker unexpectedly contains %s", name)
		}
	}
	if first != load() {
		t.Fatal("worker bytes must be stable for an unchanged shell")
	}
	files["api/cities.js"].Data = []byte("changed API")
	if first != load() {
		t.Fatal("a non-shell file changed the worker")
	}
	files["app/views/page.js"].Data = []byte("export const page = 'second';")
	if first == load() {
		t.Fatal("editing an imported module must update the offline shell version")
	}
}

func TestNoFallbackListingsOrBlockedAssets(t *testing.T) {
	h := makeHandler(t, buildFiles())
	for _, target := range []string{
		"/unmatched/path", "/assets/absent.js", "/assets", "/assets/", "/icons/nested/",
		"/.hidden", "/%2Ehidden", "/assets/.private/payload.js", "/assets/index-DKOxbGN-.js.map",
		"/assets/file.MAP", "/assets/file.MAP%20", "/assets/index-DKOxbGN-.js.",
		"/assets/../index.html", "/assets/%2e%2e/index.html", "/assets%2Findex-DKOxbGN-.js",
		"/assets//index-DKOxbGN-.js", "/assets%5Cindex-DKOxbGN-.js", "/index.html::$DATA", "/index.html%00",
	} {
		t.Run(target, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				w := request(h, method, target)
				if w.Code != http.StatusNotFound || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), entry) || (method == http.MethodHead && w.Body.Len() != 0) {
					t.Errorf("%s: expected a direct 404, got status=%d, headers=%v, body=%q", method, w.Code, w.Header(), w.Body.String())
				}
			}
		})
	}
}

func TestNonReadSeeker(t *testing.T) {
	type fileWithoutSeek struct{ fs.File }
	file, err := New(openFunc(func(name string) (fs.File, error) {
		f, err := buildFiles().Open(name)
		return fileWithoutSeek{f}, err
	}))
	if err != nil {
		t.Fatal(err)
	}
	w := request(file, http.MethodGet, "/")
	if w.Code != http.StatusOK || w.Body.String() != entry {
		t.Fatalf("status=%d, body=%q", w.Code, w.Body.String())
	}
}

type openFunc func(string) (fs.File, error)

func (open openFunc) Open(name string) (fs.File, error) { return open(name) }

func TestRejectsNonRetrievalMethods(t *testing.T) {
	h := makeHandler(t, buildFiles())
	for _, method := range []string{http.MethodPost, http.MethodOptions, http.MethodPut, http.MethodDelete} {
		w := request(h, method, "/")
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: status=%d, Allow=%q", method, w.Code, w.Header().Get("Allow"))
		}
	}
}

func TestRejectsDiskSymlinks(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	for _, file := range []string{filepath.Join(dir, "index.html"), filepath.Join(outside, "data.js")} {
		if err := os.WriteFile(file, []byte(entry), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, dest := range map[string]string{"link.js": filepath.Join(outside, "data.js"), "linked-dir": outside} {
		if err := os.Symlink(dest, filepath.Join(dir, link)); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
	}
	h := makeHandler(t, os.DirFS(dir))
	for _, target := range []string{"/link.js", "/linked-dir/data.js"} {
		if w := request(h, http.MethodGet, target); w.Code != http.StatusNotFound {
			t.Errorf("%s: status=%d, want 404", target, w.Code)
		}
	}
	onlyLink := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, "index.html"), filepath.Join(onlyLink, "index.html")); err != nil {
		t.Fatal(err)
	}
	if _, err := New(os.DirFS(onlyLink)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("New should reject symlink index.html, err=%v", err)
	}
}
