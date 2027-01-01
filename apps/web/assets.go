// Package webassets exposes the Web/PWA source files embedded in the Go binary.
package webassets

import (
	"embed"
	"io/fs"
)

//go:embed static
var static embed.FS

// Embedded returns the browser-ready source files, rooted at static.
func Embedded() fs.FS {
	assets, err := fs.Sub(static, "static")
	if err != nil {
		panic(err)
	}
	return assets
}
