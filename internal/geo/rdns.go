package geo

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	rdnsTimeout  = 500 * time.Millisecond
	rdnsPoolSize = 4 // small worker pool bounding concurrent in-flight lookups
)

// Resolver performs reverse DNS lookups with an in-memory cache (including
// negative results) and a bounded pool of concurrent in-flight lookups. It is
// safe for concurrent use and is meant to be called from background
// enrichment goroutines, never from the packet-processing path.
type Resolver struct {
	dns     *net.Resolver
	timeout time.Duration

	mu    sync.Mutex
	cache map[string]string // resolved hostname, or "" for none/failed/timed out

	sem chan struct{}
}

// NewResolver constructs a Resolver using the system default DNS resolver.
func NewResolver() *Resolver {
	return &Resolver{
		dns:     net.DefaultResolver,
		timeout: rdnsTimeout,
		cache:   make(map[string]string),
		sem:     make(chan struct{}, rdnsPoolSize),
	}
}

// Lookup returns the reverse DNS name for ip, or "" if there is none, the
// lookup fails, or it exceeds its timeout. Results, including negative ones,
// are cached for the lifetime of the Resolver so repeat lookups are free.
func (r *Resolver) Lookup(ip string) string {
	if name, ok := r.cached(ip); ok {
		return name
	}

	// Bound the number of concurrent lookups in flight.
	r.sem <- struct{}{}
	defer func() { <-r.sem }()

	// Another goroutine may have resolved (and cached) ip while we were
	// waiting for a worker slot.
	if name, ok := r.cached(ip); ok {
		return name
	}

	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()

	name := ""
	if names, err := r.dns.LookupAddr(ctx, ip); err == nil && len(names) > 0 {
		name = strings.TrimSuffix(names[0], ".")
	}

	r.mu.Lock()
	r.cache[ip] = name
	r.mu.Unlock()
	return name
}

func (r *Resolver) cached(ip string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	name, ok := r.cache[ip]
	return name, ok
}
