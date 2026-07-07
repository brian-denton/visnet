package server

import (
	"sort"
	"time"

	"visual-network/internal/model"
)

// flowKey identifies a flow by (srcIP, dstIP, dstPort, proto), matching the
// aggregation key from the capture spec.
type flowKey struct {
	src     string
	dst     string
	dstPort int
	proto   string
}

// flowState carries per-flow counters and the last time it was seen.
type flowState struct {
	bytes    int64
	packets  int64
	lastSeen time.Time
	srcPort  int    // last-seen source port for this flow
	dir      string // last-seen direction ("in" | "out" | "lateral")
}

// talker accumulates bytes for a remote IP within a time bucket.
type talker struct {
	bytes int64
	proto string
}

const (
	flowIdleTimeout = 60 * time.Second
	talkerWindowSec = 10 // top talkers measured over the last 10 seconds
)

// aggregator maintains flow state and rolling statistics over the packet
// stream. It is not safe for concurrent use; a single goroutine drives it.
type aggregator struct {
	localSet map[string]bool
	now      func() time.Time

	flows      map[flowKey]*flowState
	totalBytes int64

	// Counters accumulated since the last snapshot (i.e. over ~1s).
	inBytes  int64
	outBytes int64
	packets  int64

	// Ring of per-second buckets for the top-talker window.
	buckets   [talkerWindowSec]map[string]*talker
	bucketIdx int
}

func newAggregator(localIPs []string, now func() time.Time) *aggregator {
	if now == nil {
		now = time.Now
	}
	set := make(map[string]bool, len(localIPs))
	for _, ip := range localIPs {
		set[ip] = true
	}
	a := &aggregator{
		localSet: set,
		now:      now,
		flows:    make(map[flowKey]*flowState),
	}
	for i := range a.buckets {
		a.buckets[i] = make(map[string]*talker)
	}
	return a
}

// add folds a single packet into the running statistics.
func (a *aggregator) add(p model.Packet) {
	a.totalBytes += int64(p.Size)
	a.packets++
	switch p.Dir {
	case "in":
		a.inBytes += int64(p.Size)
	case "out":
		a.outBytes += int64(p.Size)
	}

	key := flowKey{src: p.Src, dst: p.Dst, dstPort: p.DstPort, proto: p.Proto}
	fs := a.flows[key]
	if fs == nil {
		fs = &flowState{}
		a.flows[key] = fs
	}
	fs.bytes += int64(p.Size)
	fs.packets++
	fs.lastSeen = a.now()
	fs.srcPort = p.SrcPort
	fs.dir = p.Dir

	remote := a.remoteIP(p)
	bucket := a.buckets[a.bucketIdx]
	t := bucket[remote]
	if t == nil {
		t = &talker{}
		bucket[remote] = t
	}
	t.bytes += int64(p.Size)
	t.proto = p.Proto
}

// remoteIP returns the non-local endpoint of a packet; for lateral traffic
// (neither endpoint local) it uses the destination.
func (a *aggregator) remoteIP(p model.Packet) string {
	if a.localSet[p.Src] && !a.localSet[p.Dst] {
		return p.Dst
	}
	if a.localSet[p.Dst] && !a.localSet[p.Src] {
		return p.Src
	}
	return p.Dst
}

// snapshot builds a stats snapshot for the interval that just elapsed, expires
// idle flows, resets the per-second counters, and advances the talker ring.
func (a *aggregator) snapshot(iface string, demo bool, uptime time.Duration) StatsData {
	// Expire idle flows.
	cutoff := a.now().Add(-flowIdleTimeout)
	for k, fs := range a.flows {
		if fs.lastSeen.Before(cutoff) {
			delete(a.flows, k)
		}
	}

	data := StatsData{
		BytesInPerSec:  a.inBytes,
		BytesOutPerSec: a.outBytes,
		PacketsPerSec:  a.packets,
		ActiveFlows:    len(a.flows),
		TotalBytes:     a.totalBytes,
		UptimeSec:      int64(uptime.Seconds()),
		Iface:          iface,
		Demo:           demo,
		TopTalkers:     a.topTalkers(),
	}

	// Reset per-second counters and advance the ring, clearing the bucket we
	// are about to reuse (dropping data older than the window).
	a.inBytes, a.outBytes, a.packets = 0, 0, 0
	a.bucketIdx = (a.bucketIdx + 1) % len(a.buckets)
	a.buckets[a.bucketIdx] = make(map[string]*talker)

	return data
}

// flowsForHost returns the live flows involving ip (as either endpoint),
// sorted by bytes descending and capped at maxFlowsPerHost, along with
// byte totals split by direction relative to the local machine: bytesIn is
// the sum of bytes on flows directed "in" (from ip), bytesOut is the sum for
// flows directed "out" or "lateral".
func (a *aggregator) flowsForHost(ip string) (bytesIn, bytesOut int64, flows []FlowInfo) {
	for k, fs := range a.flows {
		if k.src != ip && k.dst != ip {
			continue
		}
		if fs.dir == "in" {
			bytesIn += fs.bytes
		} else {
			bytesOut += fs.bytes
		}
		flows = append(flows, FlowInfo{
			SrcPort:    fs.srcPort,
			DstPort:    k.dstPort,
			Proto:      k.proto,
			Bytes:      fs.bytes,
			Packets:    fs.packets,
			LastSeenMs: fs.lastSeen.UnixMilli(),
			Dir:        fs.dir,
		})
	}
	sort.Slice(flows, func(i, j int) bool {
		if flows[i].Bytes != flows[j].Bytes {
			return flows[i].Bytes > flows[j].Bytes
		}
		return flows[i].DstPort < flows[j].DstPort
	})
	if len(flows) > maxFlowsPerHost {
		flows = flows[:maxFlowsPerHost]
	}
	return bytesIn, bytesOut, flows
}

// topTalkers sums the ring buckets and returns the top 8 remote IPs by bytes.
func (a *aggregator) topTalkers() []TopTalker {
	sum := make(map[string]*talker)
	for _, bucket := range a.buckets {
		for ip, t := range bucket {
			e := sum[ip]
			if e == nil {
				e = &talker{}
				sum[ip] = e
			}
			e.bytes += t.bytes
			e.proto = t.proto
		}
	}

	list := make([]TopTalker, 0, len(sum))
	for ip, t := range sum {
		list = append(list, TopTalker{IP: ip, Bytes: t.bytes, Proto: t.proto})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Bytes != list[j].Bytes {
			return list[i].Bytes > list[j].Bytes
		}
		return list[i].IP < list[j].IP
	})
	if len(list) > 8 {
		list = list[:8]
	}
	return list
}
