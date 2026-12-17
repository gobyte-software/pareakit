// Command oddoneout serves the example game: a host screen at / and the
// players' page at /play.
//
//	go run ./examples/oddoneout/cmd/oddoneout
//
// Open http://localhost:8080 on the screen everyone can see, then join from
// phones on the same network at the address the screen shows.
package main

import (
	"embed"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"time"

	"github.com/gobyte-software/pareakit"
	"github.com/gobyte-software/pareakit/client"
	"github.com/gobyte-software/pareakit/examples/oddoneout"
)

//go:embed web
var web embed.FS

var words = []string{
	"lighthouse", "pancake", "volcano", "umbrella", "dentist", "campfire",
	"submarine", "wedding", "library", "snowman", "passport", "bakery",
	"orchestra", "treadmill", "haircut", "aquarium", "picnic", "elevator",
	"karaoke", "scarecrow", "ferry", "fireworks", "sandcastle", "taxi",
}

func main() {
	addr := flag.String("addr", ":8080", "address to listen on")
	flag.Parse()

	srv := pareakit.NewServer(pareakit.Config{
		MinPlayers: 3,
		MaxPlayers: 10,
		NewGame:    func() pareakit.Game { return oddoneout.New(words) },
	})
	defer srv.Close()

	pages, err := fs.Sub(web, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /ws", srv)
	mux.Handle("POST /tables", srv.CreateHandler())
	mux.Handle("GET /pareakit.js", client.Handler())
	mux.HandleFunc("GET /play", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, pages, "play.html")
	})
	mux.Handle("GET /", http.FileServerFS(pages))

	log.Printf("oddoneout: host screen at http://localhost%s", *addr)
	server := &http.Server{
		Addr:    *addr,
		Handler: mux,
		// A client that is slow to send its request does not get to hold
		// a connection open for ever.
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(server.ListenAndServe())
}
