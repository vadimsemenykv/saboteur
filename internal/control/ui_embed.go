package control

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:ui
var embeddedUI embed.FS

func init() {
	sub, err := fs.Sub(embeddedUI, "ui")
	if err != nil {
		panic("embed: failed to sub ui: " + err.Error())
	}
	serveUI = func() http.Handler {
		return http.FileServer(http.FS(sub))
	}
}
