// Package web serves the Vite build embedded at compile time.
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

// dist* also matches dist.go so a clean checkout can build before npm runs.
// Only the dist subtree is served.
//
//go:embed dist*
var assets embed.FS

func Handler() http.Handler {
	dist, _ := fs.Sub(assets, "dist")
	return http.FileServerFS(dist)
}
