// Package web holds the built dashboard and browser client, so the binary can
// serve them. Run `make web` before `go build`.
package web

import "embed"

//go:embed all:dist
var Dist embed.FS
