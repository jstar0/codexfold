//go:build ignore

// A stand-in for the model, so that scripts/test-install.sh can run the real
// Codex without an account. It answers every request with one short message and
// appends the request to a file, which shows what Codex remembered.
//
//	go run model.go ADDRESS_FILE REQUEST_FILE
package main

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

func main() {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	requests, err := os.OpenFile(os.Args[2], os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(os.Args[1], []byte(listener.Addr().String()), 0o600); err != nil {
		log.Fatal(err)
	}
	var mu sync.Mutex
	turn := 0
	log.Fatal(http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		time.Sleep(6 * time.Second) // Codex packs old sessions while it waits
		mu.Lock()
		defer mu.Unlock()
		turn++
		_, _ = fmt.Fprintf(requests, "%s\n", body)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event, data string) { _, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data) }
		send("response.created", fmt.Sprintf(`{"type":"response.created","response":{"id":"r%d"}}`, turn))
		send("response.output_item.done", fmt.Sprintf(`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","id":"m%d","content":[{"type":"output_text","text":"answer %d"}]}}`, turn, turn))
		send("response.completed", fmt.Sprintf(`{"type":"response.completed","response":{"id":"r%d","usage":{"input_tokens":1,"input_tokens_details":null,"output_tokens":1,"output_tokens_details":null,"total_tokens":2}}}`, turn))
	})))
}
