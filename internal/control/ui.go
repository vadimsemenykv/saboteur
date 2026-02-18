package control

import (
	"io/fs"
	"net/http"
)

// serveUI returns an http.Handler that serves the embedded UI.
// It is defined as a var so it can be replaced in tests.
var serveUI = func() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// UI files are embedded in step 10. Placeholder until then.
		http.NotFound(w, r)
	})
}

// setUIFS wires the embedded file system into serveUI.
// Called from ui_embed.go once //go:embed is set up.
func setUIFS(fsys fs.FS) {
	serveUI = func() http.Handler {
		return http.FileServer(http.FS(fsys))
	}
}
