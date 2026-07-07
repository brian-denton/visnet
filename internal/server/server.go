// Package server hosts the HTTP/WebSocket surface of the app. It fans packet
// events out to every connected WebSocket client in 100ms batches, emits a
// stats snapshot every second, and serves the static UI.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"time"

	visualnetwork "visual-network"
	"visual-network/internal/geo"
	"visual-network/internal/model"
)

const (
	batchInterval = 100 * time.Millisecond
	statsInterval = 1 * time.Second
)

// Options configures a Server.
type Options struct {
	Port      int
	Iface     string
	LocalIPs  []string
	Demo      bool
	Events    <-chan model.Packet
	GeoSource geo.Source // optional; nil disables host enrichment
}

// Server ties together the WebSocket hub, the stats aggregator, the host
// registry and the HTTP listener.
type Server struct {
	opts    Options
	hub     *hub
	hosts   *hostRegistry
	queryCh chan flowQuery
	start   time.Time
	now     func() time.Time
}

// New constructs a Server.
func New(opts Options) *Server {
	s := &Server{
		opts:    opts,
		hub:     newHub(),
		start:   time.Now(),
		now:     time.Now,
		queryCh: make(chan flowQuery),
	}
	s.hosts = newHostRegistry(opts.GeoSource, s.now, s.hub.broadcast)
	return s
}

// StaticHandler returns the handler used to serve the UI. The frontend is
// embedded into the binary via go:embed (see /assets.go at the repo root);
// fs.Sub strips the "web" prefix so paths line up with the served URLs.
func StaticHandler() http.Handler {
	sub, err := fs.Sub(visualnetwork.FS, "web")
	if err != nil {
		// The embed directive guarantees "web" exists at build time.
		panic(err)
	}
	return http.FileServer(http.FS(sub))
}

// Handler builds the HTTP router: /ws for the WebSocket and / for static files.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.serveWS)
	mux.HandleFunc("/api/host", s.serveHostAPI)
	mux.Handle("/", StaticHandler())
	return mux
}

// serveWS upgrades an HTTP request to a WebSocket, registers the client, and
// sends the one-time hello message.
func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		// Upgrade already wrote an error response.
		return
	}
	c := &client{hub: s.hub, conn: conn, send: make(chan []byte, sendBuffer)}
	s.hub.register(c)

	hello, _ := json.Marshal(helloMessage{
		Type: "hello",
		Data: HelloData{
			LocalIPs: s.opts.LocalIPs,
			Iface:    s.opts.Iface,
			Demo:     s.opts.Demo,
		},
	})
	// Buffer has room (just created), so this never blocks.
	c.send <- hello

	hosts, _ := json.Marshal(hostsMessage{Type: "hosts", Data: s.hosts.snapshot()})
	c.send <- hosts

	go c.writeLoop()
	go c.readLoop()
}

// Run starts the event pump and HTTP server, blocking until ctx is cancelled,
// then shuts the HTTP server down gracefully.
func (s *Server) Run(ctx context.Context) error {
	go s.pump(ctx)

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", s.opts.Port),
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	errc := make(chan error, 1)
	go func() {
		log.Printf("HTTP server listening on http://localhost:%d (ws at /ws)", s.opts.Port)
		errc <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// pump consumes packet events, batching them for broadcast every 100ms and
// emitting a stats snapshot every second. Running everything in this single
// goroutine keeps the batch buffer and aggregator lock-free.
func (s *Server) pump(ctx context.Context) {
	agg := newAggregator(s.opts.LocalIPs, s.now)

	localSet := make(map[string]bool, len(s.opts.LocalIPs))
	for _, ip := range s.opts.LocalIPs {
		localSet[ip] = true
	}

	batchTicker := time.NewTicker(batchInterval)
	defer batchTicker.Stop()
	statsTicker := time.NewTicker(statsInterval)
	defer statsTicker.Stop()

	var batch []model.Packet

	for {
		select {
		case <-ctx.Done():
			return
		case p, ok := <-s.opts.Events:
			if !ok {
				// Source closed; keep serving clients with idle stats.
				s.opts.Events = nil
				continue
			}
			batch = append(batch, p)
			agg.add(p)
			// Track every remote (non-local) endpoint for host enrichment.
			// touch() is cheap (map lookup) except on first sighting, when
			// it kicks off enrichment on its own goroutine.
			if !localSet[p.Src] {
				s.hosts.touch(p.Src)
			}
			if !localSet[p.Dst] {
				s.hosts.touch(p.Dst)
			}
		case <-batchTicker.C:
			if len(batch) == 0 {
				continue
			}
			msg, err := json.Marshal(packetsMessage{Type: "packets", Events: batch})
			if err == nil {
				s.hub.broadcast(msg)
			}
			if samples := samplePayloads(batch); len(samples) > 0 {
				pmsg, err := json.Marshal(payloadsMessage{Type: "payloads", Samples: samples})
				if err == nil {
					s.hub.broadcast(pmsg)
				}
			}
			batch = batch[:0]
		case <-statsTicker.C:
			data := agg.snapshot(s.opts.Iface, s.opts.Demo, s.now().Sub(s.start))
			// Expire idle hosts in lockstep with flow expiry.
			s.hosts.expire(s.now().Add(-flowIdleTimeout))
			msg, err := json.Marshal(statsMessage{Type: "stats", Data: data})
			if err == nil {
				s.hub.broadcast(msg)
			}
		case q := <-s.queryCh:
			bytesIn, bytesOut, flows := agg.flowsForHost(q.ip)
			q.resp <- flowQueryResult{bytesIn: bytesIn, bytesOut: bytesOut, flows: flows}
		}
	}
}
