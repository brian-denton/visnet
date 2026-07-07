package server

import (
	"encoding/json"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"

	"visual-network/internal/geo"
)

// maxFlowsPerHost caps the flows list returned by /api/host.
const maxFlowsPerHost = 50

// HostData is the enrichment payload for a single remote host, used both by
// the "host"/"hosts" WebSocket messages and (as a subset) by /api/host.
// Geo/rdns fields are omitted entirely when unknown so the frontend can fall
// back to hash placement.
type HostData struct {
	IP      string   `json:"ip"`
	Lat     *float64 `json:"lat,omitempty"`
	Lon     *float64 `json:"lon,omitempty"`
	Country string   `json:"country,omitempty"`
	City    string   `json:"city,omitempty"`
	RDNS    string   `json:"rdns,omitempty"`
	Lan     bool     `json:"lan"`
}

// hostMessage is the "host" announcement sent once, asynchronously, the
// first time a remote host is seen (after enrichment completes).
type hostMessage struct {
	Type string   `json:"type"`
	Data HostData `json:"data"`
}

// hostsMessage is the full current registry, sent once right after "hello"
// when a client connects.
type hostsMessage struct {
	Type string     `json:"type"`
	Data []HostData `json:"data"`
}

// FlowInfo is a single live flow belonging to a host, as returned by
// /api/host.
type FlowInfo struct {
	SrcPort    int    `json:"srcPort"`
	DstPort    int    `json:"dstPort"`
	Proto      string `json:"proto"`
	Bytes      int64  `json:"bytes"`
	Packets    int64  `json:"packets"`
	LastSeenMs int64  `json:"lastSeenMs"`
	Dir        string `json:"dir"`
}

// hostDetailResponse is the body of GET /api/host?ip=...
type hostDetailResponse struct {
	IP       string     `json:"ip"`
	RDNS     string     `json:"rdns,omitempty"`
	Country  string     `json:"country,omitempty"`
	City     string     `json:"city,omitempty"`
	Lat      *float64   `json:"lat,omitempty"`
	Lon      *float64   `json:"lon,omitempty"`
	Lan      bool       `json:"lan"`
	BytesIn  int64      `json:"bytesIn"`
	BytesOut int64      `json:"bytesOut"`
	Flows    []FlowInfo `json:"flows"`
}

// hostEntry is the registry's internal record for a single remote host.
type hostEntry struct {
	ip       string
	info     geo.Info
	lan      bool
	lastSeen time.Time
}

// hostRegistry tracks every remote (non-local) IP seen on the wire. On first
// sighting of an IP it enriches asynchronously (geo + rdns) via source, then
// broadcasts a "host" message; entries idle past flowIdleTimeout are expired
// so the registry doesn't grow unbounded, and a host that reappears later is
// treated as new (re-enriched and re-announced). hostRegistry is safe for
// concurrent use.
type hostRegistry struct {
	source    geo.Source
	now       func() time.Time
	broadcast func([]byte)

	mu      sync.Mutex
	hosts   map[string]*hostEntry
	pending map[string]bool
}

func newHostRegistry(source geo.Source, now func() time.Time, broadcast func([]byte)) *hostRegistry {
	if now == nil {
		now = time.Now
	}
	return &hostRegistry{
		source:    source,
		now:       now,
		broadcast: broadcast,
		hosts:     make(map[string]*hostEntry),
		pending:   make(map[string]bool),
	}
}

// touch records a sighting of ip. On first sighting (and only then) it
// kicks off asynchronous enrichment that, once complete, adds the host to
// the registry and broadcasts a "host" message. Safe for concurrent use;
// cheap enough to call on every packet.
func (r *hostRegistry) touch(ip string) {
	r.mu.Lock()
	now := r.now()
	if e, ok := r.hosts[ip]; ok {
		e.lastSeen = now
		r.mu.Unlock()
		return
	}
	if r.pending[ip] {
		r.mu.Unlock()
		return
	}
	r.pending[ip] = true
	r.mu.Unlock()

	go r.enrich(ip, now)
}

// enrich performs the (potentially slow) geo/rdns lookup off the packet
// path, then registers and announces the host.
func (r *hostRegistry) enrich(ip string, seenAt time.Time) {
	var info geo.Info
	if r.source != nil {
		info = r.source.Lookup(ip)
	}
	entry := &hostEntry{ip: ip, info: info, lan: geo.IsLAN(ip), lastSeen: seenAt}

	r.mu.Lock()
	delete(r.pending, ip)
	r.hosts[ip] = entry
	r.mu.Unlock()

	if r.broadcast == nil {
		return
	}
	msg, err := json.Marshal(hostMessage{Type: "host", Data: hostDataFrom(entry)})
	if err == nil {
		r.broadcast(msg)
	}
}

// expire drops entries last seen before cutoff.
func (r *hostRegistry) expire(cutoff time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for ip, e := range r.hosts {
		if e.lastSeen.Before(cutoff) {
			delete(r.hosts, ip)
		}
	}
}

// snapshot returns every currently-registered host as HostData, sorted by IP
// for deterministic output.
func (r *hostRegistry) snapshot() []HostData {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := make([]HostData, 0, len(r.hosts))
	for _, e := range r.hosts {
		list = append(list, hostDataFrom(e))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].IP < list[j].IP })
	return list
}

// get returns a copy of the entry for ip, if known.
func (r *hostRegistry) get(ip string) (hostEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.hosts[ip]
	if !ok {
		return hostEntry{}, false
	}
	return *e, true
}

func hostDataFrom(e *hostEntry) HostData {
	return HostData{
		IP:      e.ip,
		Lat:     e.info.Lat,
		Lon:     e.info.Lon,
		Country: e.info.Country,
		City:    e.info.City,
		RDNS:    e.info.RDNS,
		Lan:     e.lan,
	}
}

// flowQuery asks the single pump goroutine (which owns the aggregator) for a
// host's live flow data, since the aggregator itself is not safe for
// concurrent use.
type flowQuery struct {
	ip   string
	resp chan flowQueryResult
}

type flowQueryResult struct {
	bytesIn  int64
	bytesOut int64
	flows    []FlowInfo
}

// flowQueryTimeout bounds how long the HTTP handler waits on the pump
// goroutine before giving up.
const flowQueryTimeout = 2 * time.Second

// serveHostAPI handles GET /api/host?ip=<ip>.
func (s *Server) serveHostAPI(w http.ResponseWriter, r *http.Request) {
	ip := r.URL.Query().Get("ip")
	if ip == "" || net.ParseIP(ip) == nil {
		writeJSONError(w, http.StatusBadRequest, "missing or invalid ip parameter")
		return
	}

	entry, ok := s.hosts.get(ip)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "unknown host")
		return
	}

	resp := make(chan flowQueryResult, 1)
	select {
	case s.queryCh <- flowQuery{ip: ip, resp: resp}:
	case <-time.After(flowQueryTimeout):
		writeJSONError(w, http.StatusServiceUnavailable, "flow data unavailable")
		return
	}

	var fq flowQueryResult
	select {
	case fq = <-resp:
	case <-time.After(flowQueryTimeout):
		writeJSONError(w, http.StatusServiceUnavailable, "flow data unavailable")
		return
	}

	flows := fq.flows
	if flows == nil {
		flows = []FlowInfo{}
	}
	detail := hostDetailResponse{
		IP:       entry.ip,
		RDNS:     entry.info.RDNS,
		Country:  entry.info.Country,
		City:     entry.info.City,
		Lat:      entry.info.Lat,
		Lon:      entry.info.Lon,
		Lan:      entry.lan,
		BytesIn:  fq.bytesIn,
		BytesOut: fq.bytesOut,
		Flows:    flows,
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(detail)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
