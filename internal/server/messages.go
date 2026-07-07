package server

import "visual-network/internal/model"

// packetsMessage is the "packets" batch sent every 100ms when events exist.
type packetsMessage struct {
	Type   string         `json:"type"`
	Events []model.Packet `json:"events"`
}

// statsMessage is the "stats" snapshot sent every 1s.
type statsMessage struct {
	Type string    `json:"type"`
	Data StatsData `json:"data"`
}

// StatsData is the payload of a stats snapshot.
type StatsData struct {
	BytesInPerSec  int64       `json:"bytesInPerSec"`
	BytesOutPerSec int64       `json:"bytesOutPerSec"`
	PacketsPerSec  int64       `json:"packetsPerSec"`
	ActiveFlows    int         `json:"activeFlows"`
	TotalBytes     int64       `json:"totalBytes"`
	UptimeSec      int64       `json:"uptimeSec"`
	Iface          string      `json:"iface"`
	Demo           bool        `json:"demo"`
	TopTalkers     []TopTalker `json:"topTalkers"`
}

// TopTalker is a single remote host in the top-talkers list.
type TopTalker struct {
	IP    string `json:"ip"`
	Bytes int64  `json:"bytes"`
	Proto string `json:"proto"`
}

// helloMessage is the "hello" sent once on connect.
type helloMessage struct {
	Type string    `json:"type"`
	Data HelloData `json:"data"`
}

// HelloData is the payload of the hello message.
type HelloData struct {
	LocalIPs []string `json:"localIPs"`
	Iface    string   `json:"iface"`
	Demo     bool     `json:"demo"`
}
