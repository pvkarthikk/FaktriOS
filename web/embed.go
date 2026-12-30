// Package web embeds the built React + TypeScript + Vite Web UI assets into the Go binary (B6).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var rawDist embed.FS

// DistFS returns the embedded filesystem rooted at web/dist.
func DistFS() (fs.FS, error) {
	return fs.Sub(rawDist, "dist")
}
