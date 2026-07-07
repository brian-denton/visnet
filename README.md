# VisNet — Traffic Mandala

> ⚠️ **This project was 100% vibe coded.** No traditional engineering discipline was harmed in the making of this project.

A real-time network traffic visualizer that captures live packets from your machine and renders them as an animated mandala in the browser. Each protocol (HTTPS, DNS, SSH, QUIC, HTTP, NTP, ICMP, etc.) gets its own color and arc on the visualization. A live data stream panel, top-talkers sidebar, and host inspector panel round out the UI.

## Features

- Live packet capture via libpcap with automatic interface detection
- Protocol classification (DNS, mDNS, HTTPS, QUIC, HTTP, SSH, NTP, ICMP, TCP, UDP)
- Optional GeoIP enrichment via a MaxMind GeoLite2-City database
- Reverse DNS lookups for remote hosts
- LAN host detection
- WebSocket streaming to browser clients
- WebGL-rendered traffic mandala
- **Demo mode** — no capture, no root required; runs fully synthetic traffic so you can see the visualization without any special setup

---

## Requirements

| Dependency               | Notes                                                       |
| ------------------------ | ----------------------------------------------------------- |
| Go 1.21+                 | Tested on 1.26                                              |
| libpcap                  | Required for live capture (`brew install libpcap` on macOS) |
| `sudo` / root            | Live capture requires elevated privileges                   |
| MaxMind GeoLite2-City DB | Optional — enables geolocation of remote IPs                |

---

## Quick Start

### Demo mode (no root, no libpcap required)

```bash
make run-demo
```

Then open [http://localhost:8080](http://localhost:8080) in your browser. Synthetic traffic will animate immediately.

### Live capture

```bash
sudo bin/visnet
```

Or build first, then run:

```bash
make build
sudo bin/visnet -iface en0
```

---

## Build

```bash
make build
# produces bin/visnet
```

To embed a version string:

```bash
VERSION=1.2.3 make build
```

### Create a distributable tarball

```bash
make dist
# produces dist/visnet-<version>-darwin-<arch>.tar.gz
```

---

## CLI Flags

| Flag       | Default  | Description                                                                                       |
| ---------- | -------- | ------------------------------------------------------------------------------------------------- |
| `-iface`   | _(auto)_ | Network interface to capture on. Defaults to the first non-loopback up interface with an address. |
| `-port`    | `8080`   | HTTP port to serve the web UI on.                                                                 |
| `-demo`    | `false`  | Run in demo mode with synthetic traffic — no capture, no root needed.                             |
| `-geoipdb` | _(none)_ | Path to a MaxMind GeoLite2-City `.mmdb` file for host geolocation.                                |
| `-version` | `false`  | Print the build version and exit.                                                                 |

---

## Development Environment

### 1. Clone the repo

```bash
git clone https://github.com/youruser/visual-network.git
cd visual-network
```

### 2. Install Go

Install Go 1.21 or later from [go.dev/dl](https://go.dev/dl/) or via Homebrew:

```bash
brew install go
```

### 3. Install libpcap (macOS)

```bash
brew install libpcap
```

On Linux:

```bash
sudo apt install libpcap-dev   # Debian/Ubuntu
sudo dnf install libpcap-devel # Fedora/RHEL
```

### 4. Install Go dependencies

```bash
go mod download
```

### 5. Run in demo mode (no root needed)

```bash
make run-demo
```

Open [http://localhost:8080](http://localhost:8080). The frontend auto-connects via WebSocket and the mandala starts animating.

### 6. Run with live capture

```bash
make build
sudo bin/visnet -iface en0 -port 8080
```

Replace `en0` with your actual interface name (`ifconfig` or `ip link` to list them). Omit `-iface` to let visnet pick one automatically.

### 7. (Optional) GeoIP enrichment

Download a free [MaxMind GeoLite2-City](https://dev.maxmind.com/geoip/geolite2-free-geolocation-data) database and pass the path:

```bash
sudo bin/visnet -geoipdb /path/to/GeoLite2-City.mmdb
```

---

## Project Layout

```
cmd/visnet/       Entry point — flag parsing, wiring sources to the server
internal/
  capture/        Live packet capture engine (libpcap) + protocol classifier
  demo/           Synthetic traffic generator for demo mode
  geo/            GeoIP, reverse DNS, LAN detection
  model/          Shared packet event type
  server/         WebSocket hub, aggregator, HTTP handlers
web/              Static frontend (HTML, CSS, WebGL/JS)
assets.go         Embeds web/ into the binary via go:embed
```

---

## Makefile Targets

| Target          | Description                         |
| --------------- | ----------------------------------- |
| `make build`    | Compile `bin/visnet`                |
| `make run-demo` | Build and run in demo mode          |
| `make test`     | Run all Go tests                    |
| `make vet`      | Run `go vet`                        |
| `make fmt`      | Check formatting with `gofmt`       |
| `make dist`     | Build and package a release tarball |
| `make clean`    | Remove `bin/` and `dist/`           |

---

## License

MIT
