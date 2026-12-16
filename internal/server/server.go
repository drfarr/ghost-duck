package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/drfarr/ghost-duck/internal/proto"
)

const (
	readLimit    = 8 << 10
	writeTimeout = 10 * time.Second
	pingEvery    = 30 * time.Second
)

// ServeHTTP upgrades the request to a WebSocket and runs the client until it
// disconnects.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: h.Origins})
	if err != nil {
		return
	}
	conn.SetReadLimit(readLimit)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	c := newClient(func() { _ = conn.CloseNow() })
	h.add(c)

	done := make(chan struct{})
	go func() {
		defer close(done)
		writePump(ctx, conn, c.send)
	}()

	for {
		var m proto.Msg
		if err := wsjson.Read(ctx, conn, &m); err != nil {
			break
		}
		h.handle(c, m)
	}

	h.remove(c) // closes c.send, which ends writePump
	<-done
}

func writePump(ctx context.Context, conn *websocket.Conn, send <-chan proto.Msg) {
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()

	for {
		select {
		case m, ok := <-send:
			if !ok {
				_ = conn.Close(websocket.StatusNormalClosure, "")
				return
			}
			wctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := wsjson.Write(wctx, conn, m)
			cancel()
			if err != nil {
				_ = conn.CloseNow()
				return
			}
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				_ = conn.CloseNow()
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// NewMux routes /ws to the relay, /stats to per-region counts and /healthz
// to a liveness check.
func NewMux(h *Hub) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/ws", h)
	mux.HandleFunc("/stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(h.Stats())
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintln(w, "ghost duck relay. Chat with: go install github.com/drfarr/ghost-duck@latest && ghost-duck chat")
	})
	return mux
}

// ListenAndServe runs the relay on addr until ctx is cancelled. origins
// replaces DefaultOrigins when it isn't empty.
func ListenAndServe(ctx context.Context, addr string, origins []string) error {
	h := NewHub()
	if len(origins) > 0 {
		h.Origins = origins
	}
	srv := &http.Server{Addr: addr, Handler: NewMux(h), ReadHeaderTimeout: 10 * time.Second}

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Printf("ghost duck relay listening on %s (websocket path /ws)", addr)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := srv.Shutdown(shutdownCtx)
		if errors.Is(err, context.DeadlineExceeded) {
			return srv.Close()
		}
		return err
	}
}
