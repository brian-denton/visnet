package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"visual-network/internal/model"
)

// TestWebSocketHelloAndPackets verifies that a client connecting to /ws
// receives the hello message immediately and then a batched packets message
// once events flow, exercising the full pump/hub/serveWS path.
func TestWebSocketHelloAndPackets(t *testing.T) {
	events := make(chan model.Packet, 16)
	srv := New(Options{
		Port:     0,
		Iface:    "demo0",
		LocalIPs: []string{"192.168.1.10"},
		Demo:     true,
		Events:   events,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.pump(ctx)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("expected 101 switching protocols, got %d", resp.StatusCode)
	}

	// 1. Hello arrives first.
	var hello helloMessage
	if err := readJSON(t, conn, &hello); err != nil {
		t.Fatalf("read hello: %v", err)
	}
	if hello.Type != "hello" {
		t.Fatalf("expected hello, got %q", hello.Type)
	}
	if !hello.Data.Demo || hello.Data.Iface != "demo0" || len(hello.Data.LocalIPs) != 1 {
		t.Fatalf("unexpected hello payload: %+v", hello.Data)
	}

	// 2. Feed an event; expect a batched packets message within a few ticks.
	events <- model.Packet{
		TS: time.Now().UnixMilli(), Src: "142.250.72.14", Dst: "192.168.1.10",
		SrcPort: 443, DstPort: 52344, Proto: "https", Size: 1420, Dir: "in",
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		var raw map[string]json.RawMessage
		if err := readJSON(t, conn, &raw); err != nil {
			t.Fatalf("read message: %v", err)
		}
		var typ string
		_ = json.Unmarshal(raw["type"], &typ)
		if typ == "packets" {
			var pm packetsMessage
			b, _ := json.Marshal(map[string]json.RawMessage{"type": raw["type"], "events": raw["events"]})
			if err := json.Unmarshal(b, &pm); err != nil {
				t.Fatalf("decode packets: %v", err)
			}
			if len(pm.Events) != 1 || pm.Events[0].Proto != "https" {
				t.Fatalf("unexpected packets payload: %+v", pm.Events)
			}
			return // success
		}
		if time.Now().After(deadline) {
			t.Fatalf("did not receive packets message in time")
		}
	}
}

func readJSON(t *testing.T, conn *websocket.Conn, v any) error {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// TestClassificationThroughAggregator is a small sanity check that the stats
// snapshot reports expected direction accounting.
func TestAggregatorSnapshot(t *testing.T) {
	agg := newAggregator([]string{"192.168.1.10"}, time.Now)
	agg.add(model.Packet{Src: "1.1.1.1", Dst: "192.168.1.10", DstPort: 52000, Proto: "https", Size: 1000, Dir: "in"})
	agg.add(model.Packet{Src: "192.168.1.10", Dst: "1.1.1.1", DstPort: 443, Proto: "https", Size: 200, Dir: "out"})

	data := agg.snapshot("demo0", true, 5*time.Second)
	if data.BytesInPerSec != 1000 || data.BytesOutPerSec != 200 {
		t.Fatalf("byte accounting wrong: %+v", data)
	}
	if data.PacketsPerSec != 2 {
		t.Fatalf("expected 2 packets, got %d", data.PacketsPerSec)
	}
	if data.ActiveFlows != 2 {
		t.Fatalf("expected 2 flows, got %d", data.ActiveFlows)
	}
	if data.TotalBytes != 1200 {
		t.Fatalf("expected 1200 total bytes, got %d", data.TotalBytes)
	}
	if len(data.TopTalkers) != 1 || data.TopTalkers[0].IP != "1.1.1.1" {
		t.Fatalf("unexpected top talkers: %+v", data.TopTalkers)
	}
}
