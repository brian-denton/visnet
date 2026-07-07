package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"visual-network/internal/geo"
	"visual-network/internal/model"
)

// testRemoteIP is a public, non-LAN address (TEST-NET-3, RFC 5737) used
// throughout these tests as a "remote host".
const testRemoteIP = "203.0.113.5"

// fakeGeoSource is a geo.Source stub returning canned metadata for
// testRemoteIP and nothing for anything else, standing in for a real GeoIP
// database + DNS resolver in tests.
type fakeGeoSource struct{}

func (fakeGeoSource) Lookup(ip string) geo.Info {
	if ip != testRemoteIP {
		return geo.Info{}
	}
	lat, lon := 37.42, -122.08
	return geo.Info{
		Lat: &lat, Lon: &lon,
		Country: "US", City: "Mountain View",
		RDNS: "test-host.example.com",
	}
}

// waitForHost polls the registry until ip is present or timeout elapses.
func waitForHost(t *testing.T, reg *hostRegistry, ip string, timeout time.Duration) hostEntry {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if e, ok := reg.get(ip); ok {
			return e
		}
		if time.Now().After(deadline) {
			t.Fatalf("host %s not registered within %s", ip, timeout)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForCount polls fn until it returns want or timeout elapses.
func waitForCount(t *testing.T, fn func() int, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if got := fn(); got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("count did not reach %d within %s (last=%d)", want, timeout, fn())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestHostRegistryTouchAnnouncesAndExpires exercises the registry directly:
// first sighting enriches and announces exactly once, a repeat sighting does
// not re-announce, and after expiry the host is gone and reappearing
// announces it again.
func TestHostRegistryTouchAnnouncesAndExpires(t *testing.T) {
	var mu sync.Mutex
	var broadcasts [][]byte
	record := func(msg []byte) {
		mu.Lock()
		defer mu.Unlock()
		broadcasts = append(broadcasts, msg)
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(broadcasts)
	}

	now := time.Now()
	reg := newHostRegistry(fakeGeoSource{}, func() time.Time { return now }, record)

	reg.touch(testRemoteIP)
	entry := waitForHost(t, reg, testRemoteIP, time.Second)
	waitForCount(t, count, 1, time.Second)

	if entry.lan {
		t.Fatalf("expected lan=false for public IP, got true")
	}
	if entry.info.Country != "US" || entry.info.City != "Mountain View" {
		t.Fatalf("unexpected geo info: %+v", entry.info)
	}
	if entry.info.Lat == nil || entry.info.Lon == nil || *entry.info.Lat != 37.42 || *entry.info.Lon != -122.08 {
		t.Fatalf("unexpected lat/lon: %+v", entry.info)
	}
	if entry.info.RDNS != "test-host.example.com" {
		t.Fatalf("unexpected rdns: %q", entry.info.RDNS)
	}

	if got := count(); got != 1 {
		t.Fatalf("expected exactly 1 broadcast after first sighting, got %d", got)
	}

	// Verify the broadcast message shape: {"type":"host","data":{...}}.
	mu.Lock()
	raw := broadcasts[0]
	mu.Unlock()
	var hm hostMessage
	if err := json.Unmarshal(raw, &hm); err != nil {
		t.Fatalf("decode host message: %v", err)
	}
	if hm.Type != "host" {
		t.Fatalf("expected type=host, got %q", hm.Type)
	}
	if hm.Data.IP != testRemoteIP || hm.Data.Lan {
		t.Fatalf("unexpected host data: %+v", hm.Data)
	}

	// Repeat sighting: no re-announce.
	reg.touch(testRemoteIP)
	time.Sleep(20 * time.Millisecond)
	if got := count(); got != 1 {
		t.Fatalf("expected no re-announce on repeat sighting, got %d broadcasts", got)
	}

	// Expire it, then confirm it's gone.
	reg.expire(now.Add(time.Nanosecond))
	if _, ok := reg.get(testRemoteIP); ok {
		t.Fatalf("expected host to be expired")
	}

	// Reappearance re-announces.
	reg.touch(testRemoteIP)
	waitForHost(t, reg, testRemoteIP, time.Second)
	waitForCount(t, count, 2, time.Second)
}

// TestHostsSnapshotOmitsUnknownFields checks that an entry with no geo info
// (e.g. a LAN host, or a source that returned nothing) marshals without
// lat/lon/country/city/rdns present at all.
func TestHostsSnapshotOmitsUnknownFields(t *testing.T) {
	reg := newHostRegistry(fakeGeoSource{}, time.Now, func([]byte) {})
	const lanIP = "192.168.1.23"
	reg.touch(lanIP)
	waitForHost(t, reg, lanIP, time.Second)

	list := reg.snapshot()
	if len(list) != 1 {
		t.Fatalf("expected 1 host, got %d", len(list))
	}
	b, err := json.Marshal(list[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	for _, field := range []string{`"lat"`, `"lon"`, `"country"`, `"city"`, `"rdns"`} {
		if strings.Contains(s, field) {
			t.Fatalf("expected %s to be omitted from %s", field, s)
		}
	}
	if !strings.Contains(s, `"lan":true`) {
		t.Fatalf("expected lan:true for a LAN address, got %s", s)
	}
}

// TestWebSocketHostAnnounce drives the full pump/hub/serveWS path: a client
// should see hello, then hosts (the registry snapshot), then a "host"
// message once a new remote IP is observed on the wire.
func TestWebSocketHostAnnounce(t *testing.T) {
	events := make(chan model.Packet, 16)
	srv := New(Options{
		Port:      0,
		Iface:     "demo0",
		LocalIPs:  []string{"192.168.1.10"},
		Demo:      true,
		Events:    events,
		GeoSource: fakeGeoSource{},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.pump(ctx)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	var hello helloMessage
	if err := readJSON(t, conn, &hello); err != nil {
		t.Fatalf("read hello: %v", err)
	}
	if hello.Type != "hello" {
		t.Fatalf("expected hello, got %q", hello.Type)
	}

	var hostsMsg hostsMessage
	if err := readJSON(t, conn, &hostsMsg); err != nil {
		t.Fatalf("read hosts: %v", err)
	}
	if hostsMsg.Type != "hosts" {
		t.Fatalf("expected hosts, got %q", hostsMsg.Type)
	}
	if len(hostsMsg.Data) != 0 {
		t.Fatalf("expected empty initial registry, got %+v", hostsMsg.Data)
	}

	events <- model.Packet{
		TS: time.Now().UnixMilli(), Src: testRemoteIP, Dst: "192.168.1.10",
		SrcPort: 443, DstPort: 52344, Proto: "https", Size: 1420, Dir: "in",
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		var raw map[string]json.RawMessage
		if err := readJSON(t, conn, &raw); err != nil {
			t.Fatalf("read message: %v", err)
		}
		var typ string
		_ = json.Unmarshal(raw["type"], &typ)
		if typ == "host" {
			b, _ := json.Marshal(map[string]json.RawMessage{"type": raw["type"], "data": raw["data"]})
			var hm hostMessage
			if err := json.Unmarshal(b, &hm); err != nil {
				t.Fatalf("decode host message: %v", err)
			}
			if hm.Data.IP != testRemoteIP {
				t.Fatalf("unexpected host ip: %+v", hm.Data)
			}
			if hm.Data.Country != "US" || hm.Data.City != "Mountain View" {
				t.Fatalf("unexpected host geo: %+v", hm.Data)
			}
			if hm.Data.Lat == nil || hm.Data.Lon == nil {
				t.Fatalf("expected lat/lon to be present: %+v", hm.Data)
			}
			if hm.Data.RDNS != "test-host.example.com" {
				t.Fatalf("unexpected rdns: %+v", hm.Data)
			}
			if hm.Data.Lan {
				t.Fatalf("expected lan=false for public IP")
			}
			return // success
		}
		if time.Now().After(deadline) {
			t.Fatalf("did not receive host message in time")
		}
	}
}

// TestHostAPIHandler exercises GET /api/host: 200 with the documented shape
// for a known host (including its live flow), 404 for an unknown IP, and
// 400 for a missing or malformed ip parameter.
func TestHostAPIHandler(t *testing.T) {
	events := make(chan model.Packet, 16)
	srv := New(Options{
		Port:      0,
		Iface:     "demo0",
		LocalIPs:  []string{"192.168.1.10"},
		Demo:      true,
		Events:    events,
		GeoSource: fakeGeoSource{},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.pump(ctx)

	events <- model.Packet{
		TS: time.Now().UnixMilli(), Src: testRemoteIP, Dst: "192.168.1.10",
		SrcPort: 443, DstPort: 52344, Proto: "https", Size: 98765, Dir: "in",
	}
	waitForHost(t, srv.hosts, testRemoteIP, 2*time.Second)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	t.Run("known host", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/api/host?ip=" + testRemoteIP)
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
			t.Fatalf("expected application/json content type, got %q", ct)
		}
		var detail hostDetailResponse
		if err := json.NewDecoder(resp.Body).Decode(&detail); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if detail.IP != testRemoteIP {
			t.Fatalf("unexpected ip: %+v", detail)
		}
		if detail.Country != "US" || detail.City != "Mountain View" || detail.RDNS != "test-host.example.com" {
			t.Fatalf("unexpected geo/rdns: %+v", detail)
		}
		if detail.Lat == nil || detail.Lon == nil {
			t.Fatalf("expected lat/lon present: %+v", detail)
		}
		if detail.Lan {
			t.Fatalf("expected lan=false")
		}
		if detail.BytesIn != 98765 || detail.BytesOut != 0 {
			t.Fatalf("unexpected byte totals: bytesIn=%d bytesOut=%d", detail.BytesIn, detail.BytesOut)
		}
		if len(detail.Flows) != 1 {
			t.Fatalf("expected 1 flow, got %d: %+v", len(detail.Flows), detail.Flows)
		}
		f := detail.Flows[0]
		if f.SrcPort != 443 || f.DstPort != 52344 || f.Proto != "https" || f.Bytes != 98765 || f.Packets != 1 || f.Dir != "in" {
			t.Fatalf("unexpected flow: %+v", f)
		}
	})

	t.Run("unknown host", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/api/host?ip=203.0.113.250")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", resp.StatusCode)
		}
	})

	t.Run("missing ip", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/api/host")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", resp.StatusCode)
		}
	})

	t.Run("malformed ip", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/api/host?ip=not-an-ip")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", resp.StatusCode)
		}
	})
}
