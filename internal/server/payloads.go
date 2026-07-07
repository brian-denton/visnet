package server

import (
	"encoding/base64"
	"math"
	"math/rand"

	"visual-network/internal/model"
)

// maxPayloadSamplesPerBatch caps how many payload samples are sent in a
// single "payloads" batch (every batchInterval), so one bulk flow can't
// flood the frontend with samples.
const maxPayloadSamplesPerBatch = 4

// PayloadSample is a single sampled packet payload, part of the "payloads"
// WebSocket message.
type PayloadSample struct {
	TS      int64   `json:"ts"`
	Src     string  `json:"src"`
	Dst     string  `json:"dst"`
	Proto   string  `json:"proto"`
	Dir     string  `json:"dir"`
	Size    int     `json:"size"`
	Bytes   string  `json:"bytes"`   // base64 of up to model.MaxPayloadBytes payload bytes
	Entropy float64 `json:"entropy"` // Shannon entropy of Bytes, in bits/byte, rounded to 2 decimals
}

// payloadsMessage is the "payloads" batch sent every batchInterval (like
// "packets") whenever at least one sample exists.
type payloadsMessage struct {
	Type    string          `json:"type"`
	Samples []PayloadSample `json:"samples"`
}

// shannonEntropy computes the Shannon entropy of b, in bits per byte
// (0 when empty or when every byte is identical, up to 8 for a maximally
// diverse byte distribution).
func shannonEntropy(b []byte) float64 {
	if len(b) == 0 {
		return 0
	}
	var counts [256]int
	for _, c := range b {
		counts[c]++
	}
	n := float64(len(b))
	var h float64
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / n
		h -= p * math.Log2(p)
	}
	return h
}

// round2 rounds v to 2 decimal places.
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// samplePayloads picks up to maxPayloadSamplesPerBatch packets carrying a
// payload out of batch, via reservoir sampling so that every eligible packet
// in the batch has an equal chance of being picked regardless of arrival
// order -- a bulk flow that dominates the batch numerically doesn't starve
// other flows out of the sample. It returns nil when nothing is eligible.
func samplePayloads(batch []model.Packet) []PayloadSample {
	var reservoir []model.Packet
	seen := 0
	for _, p := range batch {
		if len(p.Payload) == 0 {
			continue
		}
		seen++
		switch {
		case len(reservoir) < maxPayloadSamplesPerBatch:
			reservoir = append(reservoir, p)
		default:
			// Algorithm R: replace a random prior pick with probability
			// maxPayloadSamplesPerBatch/seen.
			j := rand.Intn(seen)
			if j < maxPayloadSamplesPerBatch {
				reservoir[j] = p
			}
		}
	}
	if len(reservoir) == 0 {
		return nil
	}

	samples := make([]PayloadSample, len(reservoir))
	for i, p := range reservoir {
		payload := p.Payload
		if len(payload) > model.MaxPayloadBytes {
			payload = payload[:model.MaxPayloadBytes]
		}
		samples[i] = PayloadSample{
			TS:      p.TS,
			Src:     p.Src,
			Dst:     p.Dst,
			Proto:   p.Proto,
			Dir:     p.Dir,
			Size:    p.Size,
			Bytes:   base64.StdEncoding.EncodeToString(payload),
			Entropy: round2(shannonEntropy(payload)),
		}
	}
	return samples
}
