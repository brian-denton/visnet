package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"visual-network/internal/model"
)

// TestShannonEntropyKnownValues checks the two textbook boundary cases: a
// buffer of a single repeated byte carries no information (entropy 0), and a
// buffer containing every byte value 0-255 exactly once is a uniform
// distribution over the full alphabet (entropy exactly 8).
func TestShannonEntropyKnownValues(t *testing.T) {
	same := make([]byte, 64)
	for i := range same {
		same[i] = 0x42
	}
	if got := shannonEntropy(same); got != 0 {
		t.Fatalf("all-same-byte entropy = %v, want 0", got)
	}

	uniform := make([]byte, 256)
	for i := range uniform {
		uniform[i] = byte(i)
	}
	if got := shannonEntropy(uniform); math.Abs(got-8) > 1e-9 {
		t.Fatalf("uniform 0-255 entropy = %v, want 8", got)
	}

	if got := shannonEntropy(nil); got != 0 {
		t.Fatalf("empty entropy = %v, want 0", got)
	}
}

// TestSamplePayloadsCapAndShape verifies the "payloads" message shape (each
// sample carries valid base64 bytes and a plausible entropy) and that the
// ≤4-per-batch cap holds even when far more than 4 packets in the batch
// carry a payload.
func TestSamplePayloadsCapAndShape(t *testing.T) {
	var batch []model.Packet
	for i := 0; i < 50; i++ {
		batch = append(batch, model.Packet{
			TS: int64(1000 + i), Src: "1.1.1.1", Dst: "192.168.1.10",
			SrcPort: 443, DstPort: 50000 + i, Proto: "https", Size: 1400, Dir: "in",
			Payload: []byte{0x17, 0x03, 0x03, byte(i), byte(i * 3)},
		})
	}
	// A few packets with no payload should never be sampled.
	batch = append(batch, model.Packet{TS: 2000, Src: "1.1.1.1", Dst: "192.168.1.10", Proto: "icmp", Size: 64, Dir: "in"})

	samples := samplePayloads(batch)
	if len(samples) != maxPayloadSamplesPerBatch {
		t.Fatalf("expected %d samples, got %d", maxPayloadSamplesPerBatch, len(samples))
	}

	for _, s := range samples {
		if s.Proto != "https" {
			t.Fatalf("unexpected proto sampled: %+v", s)
		}
		raw, err := base64.StdEncoding.DecodeString(s.Bytes)
		if err != nil {
			t.Fatalf("bytes not valid base64: %v", err)
		}
		if len(raw) == 0 {
			t.Fatalf("decoded payload is empty for sample %+v", s)
		}
		if s.Entropy < 0 || s.Entropy > 8 {
			t.Fatalf("entropy out of range [0,8]: %+v", s)
		}
	}

	// Empty payloads, and a batch with nothing eligible, both yield nil.
	if got := samplePayloads(nil); got != nil {
		t.Fatalf("expected nil for empty batch, got %+v", got)
	}
	noPayload := []model.Packet{{TS: 1, Src: "a", Dst: "b", Proto: "icmp", Size: 64, Dir: "in"}}
	if got := samplePayloads(noPayload); got != nil {
		t.Fatalf("expected nil when no packet carries a payload, got %+v", got)
	}

	// Fewer eligible packets than the cap: every one of them is included.
	small := batch[:2]
	if got := samplePayloads(small); len(got) != 2 {
		t.Fatalf("expected 2 samples from a small batch, got %d", len(got))
	}
}

// TestWebSocketPayloadsMessage exercises the full pump/hub/serveWS path (like
// TestWebSocketHelloAndPackets in server_test.go) and asserts the wire shape
// of the "payloads" message: the exact field names from the spec, valid
// base64 bytes, and the ≤4-per-100ms-batch cap, even when many more than 4
// payload-bearing packets are fed in within a single batch window.
func TestWebSocketPayloadsMessage(t *testing.T) {
	events := make(chan model.Packet, 256)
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
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Feed far more than the per-batch cap of payload-bearing packets, all
	// within what should land in a single 100ms batch.
	for i := 0; i < 20; i++ {
		events <- model.Packet{
			TS: time.Now().UnixMilli(), Src: "142.250.72.14", Dst: "192.168.1.10",
			SrcPort: 443, DstPort: 50000 + i, Proto: "https", Size: 1420, Dir: "in",
			Payload: []byte{0x17, 0x03, 0x03, byte(i), byte(i * 7), 0xAB, 0xCD},
		}
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		var raw map[string]json.RawMessage
		if err := readJSON(t, conn, &raw); err != nil {
			t.Fatalf("read message: %v", err)
		}
		var typ string
		_ = json.Unmarshal(raw["type"], &typ)
		if typ != "payloads" {
			if time.Now().After(deadline) {
				t.Fatalf("did not receive payloads message in time")
			}
			continue
		}

		var pm payloadsMessage
		b, _ := json.Marshal(map[string]json.RawMessage{"type": raw["type"], "samples": raw["samples"]})
		if err := json.Unmarshal(b, &pm); err != nil {
			t.Fatalf("decode payloads: %v", err)
		}
		if len(pm.Samples) == 0 {
			t.Fatalf("expected at least one sample")
		}
		if len(pm.Samples) > maxPayloadSamplesPerBatch {
			t.Fatalf("expected at most %d samples per batch, got %d", maxPayloadSamplesPerBatch, len(pm.Samples))
		}
		for _, s := range pm.Samples {
			if s.Src == "" || s.Dst == "" || s.Proto != "https" || s.Dir != "in" || s.Size == 0 {
				t.Fatalf("unexpected sample fields: %+v", s)
			}
			if _, err := base64.StdEncoding.DecodeString(s.Bytes); err != nil {
				t.Fatalf("sample bytes not valid base64: %v", err)
			}
			if s.Entropy < 0 || s.Entropy > 8 {
				t.Fatalf("entropy out of range: %+v", s)
			}
		}

		// Also verify the raw wire JSON uses exactly the spec's field names.
		var wire map[string]any
		if err := json.Unmarshal(b, &wire); err != nil {
			t.Fatalf("unmarshal raw wire json: %v", err)
		}
		samplesRaw, _ := wire["samples"].([]any)
		if len(samplesRaw) == 0 {
			t.Fatalf("expected samples in raw wire json")
		}
		first, _ := samplesRaw[0].(map[string]any)
		for _, field := range []string{"ts", "src", "dst", "proto", "dir", "size", "bytes", "entropy"} {
			if _, ok := first[field]; !ok {
				t.Fatalf("wire sample missing field %q: %+v", field, first)
			}
		}
		return // success
	}
}
