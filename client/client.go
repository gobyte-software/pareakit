// Package client holds pareakit.js, the browser client for a pareakit
// server, so a Go program can serve it without copying the file:
//
//	http.Handle("GET /pareakit.js", client.Handler())
//
// The file is an ES module. A page loads it with
//
//	<script type="module">
//	import { join } from "/pareakit.js";
//	</script>
package client

import (
	_ "embed"
	"net/http"
)

// JS is the source of pareakit.js.
//
//go:embed pareakit.js
var JS []byte

// Handler returns a handler that serves pareakit.js.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(JS)
	})
}
