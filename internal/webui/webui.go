// Package webui serves browser-ready source files without SPA path fallbacks.
package webui

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode"
)

// New serves files from the root of fsys, which must contain a regular index.html.
// Use a trusted filesystem confined to the static directory (e.g. os.Root.FS for disk).
func New(fsys fs.FS) (http.Handler, error) {
	if fsys == nil {
		return nil, fmt.Errorf("webui: nil filesystem")
	}
	file, _, err := openRegular(fsys, "index.html")
	if err != nil {
		return nil, fmt.Errorf("webui: open root index.html: %w", err)
	}
	file.Close()
	worker, err := prepareWorker(fsys)
	if err != nil {
		return nil, fmt.Errorf("webui: prepare service worker: %w", err)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}

		name, ok := assetPath(r)
		if !ok {
			writeError(w, r, http.StatusNotFound)
			return
		}
		if name == "sw.js" && worker != nil {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(worker))
			return
		}
		file, info, err := openRegular(fsys, name)
		if err != nil {
			writeError(w, r, http.StatusNotFound)
			return
		}
		defer file.Close()

		content, ok := file.(io.ReadSeeker)
		if !ok {
			data, err := io.ReadAll(file)
			if err != nil {
				writeError(w, r, http.StatusInternalServerError)
				return
			}
			content = bytes.NewReader(data)
		}

		ext := strings.ToLower(path.Ext(name))
		head := w.Header()
		switch ext {
		case ".html", ".htm":
			head.Set("Content-Type", "text/html; charset=utf-8")
		case ".js", ".mjs":
			head.Set("Content-Type", "text/javascript; charset=utf-8")
		case ".webmanifest":
			head.Set("Content-Type", "application/manifest+json")
		}
		head.Set("X-Content-Type-Options", "nosniff")
		head.Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, name, info.ModTime(), content)
	}), nil
}

func assetPath(r *http.Request) (string, bool) {
	// Do not let an encoded separator stand in for a real path boundary.
	if strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
		return "", false
	}
	if r.URL.Path == "/" {
		return "index.html", true
	}
	name, ok := strings.CutPrefix(r.URL.Path, "/")
	if !ok || !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) ||
		strings.IndexFunc(name, unicode.IsControl) >= 0 || strings.EqualFold(path.Ext(name), ".map") {
		return "", false
	}
	for _, part := range strings.Split(name, "/") {
		// Trailing dots and spaces may be ignored by the host filesystem.
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return "", false
		}
	}
	return name, true
}

func openRegular(fsys fs.FS, name string) (fs.File, fs.FileInfo, error) {
	// Reject symbolic links in a disk build, including links in intermediate paths.
	// The caller should still confine disk paths to a root to handle concurrent changes.
	if lfs, ok := fsys.(fs.ReadLinkFS); ok {
		var prefix string
		for part := range strings.SplitSeq(name, "/") {
			if prefix != "" {
				prefix += "/"
			}
			prefix += part
			info, err := lfs.Lstat(prefix)
			if err != nil {
				return nil, nil, err
			}
			if (prefix == name && !info.Mode().IsRegular()) || (prefix != name && !info.IsDir()) {
				return nil, nil, fs.ErrNotExist
			}
		}
	}
	file, err := fsys.Open(name)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		if err == nil {
			err = fs.ErrNotExist
		}
		return nil, nil, err
	}
	return file, info, nil
}

// prepareWorker versions the shell from the actual source bytes at startup. Custom
// static directories can provide their own worker without the two placeholders.
func prepareWorker(fsys fs.FS) ([]byte, error) {
	file, _, err := openRegular(fsys, "sw.js")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	worker, err := io.ReadAll(file)
	versionToken := []byte("__CHELAILE_SHELL_VERSION__")
	listToken := []byte(`["__CHELAILE_SHELL_FILES__"]`)
	if err != nil || !bytes.Contains(worker, versionToken) || !bytes.Contains(worker, listToken) {
		return nil, err
	}

	hash := sha256.New()
	hash.Write(worker)
	assets := make([]string, 0, 32)
	err = fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if name != "." && name != "app" && name != "vendor" && name != "icons" && !strings.HasPrefix(name, "app/") {
				return fs.SkipDir
			}
			if strings.HasPrefix(entry.Name(), ".") && name != "." {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
			return nil
		}
		ext := strings.ToLower(path.Ext(name))
		if name != "index.html" && name != "manifest.webmanifest" && ext != ".js" && ext != ".css" && ext != ".png" && ext != ".svg" {
			return nil
		}
		if name == "sw.js" || (!strings.Contains(name, "/") && name != "index.html" && name != "manifest.webmanifest") {
			return nil
		}
		file, info, err := openRegular(fsys, name)
		if err != nil {
			return err
		}
		defer file.Close()
		fmt.Fprintf(hash, "%d:%s:%d:", len(name), name, info.Size())
		if _, err := io.Copy(hash, file); err != nil {
			return err
		}
		assets = append(assets, "/"+name)
		return nil
	})
	if err != nil {
		return nil, err
	}
	list, err := json.Marshal(assets)
	if err != nil {
		return nil, err
	}
	worker = bytes.Replace(worker, versionToken, fmt.Appendf(nil, "%x", hash.Sum(nil)), 1)
	return bytes.Replace(worker, listToken, list, 1), nil
}

func writeError(w http.ResponseWriter, r *http.Request, status int) {
	if r.Method == http.MethodHead {
		w.WriteHeader(status)
		return
	}
	http.Error(w, http.StatusText(status), status)
}
