// Built-in demo data generator. Fakes the backend's three message types
// (hello / packets / stats) with lively, bursty traffic so the UI is fully
// testable without the Go backend.

const LOCAL_IP = '192.168.1.10';

const PUBLIC_HOSTS = [
  ['142.250.72.14', 'https', 3.0, 0.85],
  ['142.250.64.110', 'quic', 2.2, 0.80],
  ['104.16.132.229', 'https', 1.6, 0.75],
  ['151.101.65.140', 'https', 1.4, 0.85],
  ['13.107.42.14', 'https', 1.0, 0.70],
  ['172.217.4.46', 'quic', 1.8, 0.80],
  ['52.96.164.18', 'https', 0.8, 0.60],
  ['140.82.112.22', 'ssh', 0.7, 0.50],
  ['34.117.59.81', 'https', 0.9, 0.75],
  ['185.199.108.153', 'http', 0.7, 0.85],
  ['23.185.0.4', 'http', 0.5, 0.80],
  ['8.8.8.8', 'dns', 1.2, 0.55],
  ['1.1.1.1', 'dns', 1.0, 0.55],
  ['162.159.200.1', 'ntp', 0.25, 0.50],
  ['17.253.16.253', 'ntp', 0.2, 0.50],
  ['198.51.100.23', 'icmp', 0.3, 0.50],
  ['91.108.56.130', 'https', 0.6, 0.65],
  ['157.240.22.35', 'quic', 1.1, 0.80],
  ['64.233.180.188', 'https', 0.9, 0.75],
  ['203.0.113.7', 'other', 0.35, 0.50],
];

const LAN_HOSTS = [
  ['192.168.1.1', 'dns', 1.0, 0.55],
  ['192.168.1.34', 'tcp', 0.7, 0.50],
  ['192.168.1.50', 'https', 0.6, 0.55],
  ['192.168.1.77', 'udp', 0.8, 0.45],
  ['192.168.1.102', 'ssh', 0.5, 0.45],
  ['192.168.1.150', 'tcp', 0.4, 0.50],
  ['192.168.1.199', 'other', 0.3, 0.50],
  ['224.0.0.251', 'mdns', 0.6, 0.0],
  ['192.168.1.255', 'udp', 0.3, 0.0],
];

// Fake geolocation for a subset of the public hosts, spread across the globe
// so longitude-based placement clusters them onto different sides of the ring.
const SIM_GEO = {
  '142.250.72.14':  { lat: 37.42,  lon: -122.08, country: 'US', city: 'Mountain View', rdns: 'lga25s71-in-f14.1e100.net' },
  '104.16.132.229': { lat: 37.77,  lon: -122.42, country: 'US', city: 'San Francisco',  rdns: 'edge.cloudflare.net' },
  '151.101.65.140': { lat: 40.71,  lon: -74.01,  country: 'US', city: 'New York',       rdns: 'nyc.fastly.net' },
  '13.107.42.14':   { lat: -33.87, lon: 151.21,  country: 'AU', city: 'Sydney',         rdns: 'syd.edge.microsoft.com' },
  '203.0.113.7':    { lat: -23.55, lon: -46.63,  country: 'BR', city: 'São Paulo',      rdns: 'host7.example.com.br' },
  '91.108.56.130':  { lat: 50.11,  lon: 8.68,    country: 'DE', city: 'Frankfurt',      rdns: 'dc5.telegram.de' },
  '17.253.16.253':  { lat: 35.68,  lon: 139.69,  country: 'JP', city: 'Tokyo',          rdns: 'ntp.g.aaplimg.co.jp' },
  '8.8.8.8':        { lat: 37.75,  lon: -97.82,  country: 'US', city: 'Kansas City',     rdns: 'dns.google' },
};
// This host is deliberately enriched a few seconds late to exercise the glide.
const LATE_GEO_IP = '157.240.22.35';
const LATE_GEO = { lat: 1.35, lon: 103.82, country: 'SG', city: 'Singapore', rdns: 'edge-star-mini-singapore.fbcdn.net' };

const ALT_PROTOS = {
  https: ['https', 'https', 'https', 'tcp'],
  quic: ['quic', 'quic', 'udp'],
  http: ['http', 'tcp'],
  dns: ['dns', 'dns', 'udp'],
  ssh: ['ssh', 'ssh', 'tcp'],
  tcp: ['tcp', 'other'],
  udp: ['udp', 'other'],
  mdns: ['mdns'],
  ntp: ['ntp'],
  icmp: ['icmp'],
  other: ['other', 'tcp', 'udp'],
};

// ---------------------------------------------------------------- payloads
// Synthetic first-N payload bytes per protocol, shaped so the waterfall shows
// distinct textures: TLS/QUIC look like static (~7.9 bits/byte), HTTP/DNS show
// readable banding, NTP is near-empty. Entropy is measured (below) to match.

function pick(arr) { return arr[(Math.random() * arr.length) | 0]; }
function fillRandom(a, from, to) { for (let i = from; i < to; i++) a[i] = (Math.random() * 256) | 0; }
function writeAscii(a, from, str) {
  for (let i = 0; i < str.length && from + i < a.length; i++) a[from + i] = str.charCodeAt(i) & 0xff;
  return from + str.length;
}

const HTTP_PATHS = ['/', '/index.html', '/assets/app.js', '/api/v2/user', '/img/logo.png', '/style.css', '/search?q=network'];
const HTTP_HOSTS = ['example.com', 'cdn.site.net', 'api.service.io', 'www.google.com'];
const DNS_NAMES = [['www', 'example', 'com'], ['api', 'service', 'io'], ['mail', 'google', 'com'], ['cdn', 'fastly', 'net']];

function genPayloadBytes(proto, dir, n) {
  const a = new Uint8Array(n);
  switch (proto) {
    case 'https':
    case 'quic': {
      a[0] = Math.random() < 0.3 ? 0x16 : 0x17; a[1] = 0x03; a[2] = 0x03; // TLS record
      a[3] = (n >> 8) & 0xff; a[4] = n & 0xff;
      fillRandom(a, 5, n);
      break;
    }
    case 'http': {
      let head;
      if (dir === 'in') {
        head = 'HTTP/1.1 200 OK\r\nServer: nginx\r\nContent-Type: text/html; charset=utf-8\r\n' +
          'Content-Length: 3120\r\nCache-Control: max-age=600\r\n\r\n<!doctype html>\n<html>\n<head><title>';
      } else {
        head = 'GET ' + pick(HTTP_PATHS) + ' HTTP/1.1\r\nHost: ' + pick(HTTP_HOSTS) +
          '\r\nUser-Agent: Mozilla/5.0\r\nAccept: */*\r\nAccept-Encoding: gzip, deflate\r\n\r\n';
      }
      let p = writeAscii(a, 0, head);
      while (p < n) a[p++] = 0x20 + ((Math.random() * 95) | 0); // printable body tail
      break;
    }
    case 'dns':
    case 'mdns': {
      a[0] = proto === 'mdns' ? 0 : (Math.random() * 256) | 0;
      a[1] = proto === 'mdns' ? 0 : (Math.random() * 256) | 0;
      a[2] = 0x01; a[3] = 0x00; a[4] = 0x00; a[5] = 0x01; // 1 question
      let p = 12;
      const labels = proto === 'mdns' ? ['_airplay', '_tcp', 'local'] : pick(DNS_NAMES);
      for (const l of labels) { if (p < n) a[p++] = l.length; p = writeAscii(a, p, l); }
      if (p < n) a[p++] = 0;                 // root label
      if (p < n) a[p++] = 0; if (p < n) a[p++] = 0x01; // qtype A
      if (p < n) a[p++] = 0; if (p < n) a[p++] = 0x01; // qclass IN
      // pseudo answer/additional records: readable labels over a small alphabet
      // (lands entropy around the real-DNS ~3.5 b/B, well clear of NTP)
      while (p < n) a[p++] = 0x61 + ((Math.random() * 8) | 0);
      break;
    }
    case 'ssh': {
      if (Math.random() < 0.35) {            // occasional cleartext banner
        let p = writeAscii(a, 0, 'SSH-2.0-OpenSSH_9.6\r\n');
        while (p < n) a[p++] = 0;
      } else {
        fillRandom(a, 0, n);                 // encrypted transport — looks random
      }
      break;
    }
    case 'ntp': {
      a[0] = 0x23; a[2] = 0x06; a[3] = 0xe8; // LI/VN/Mode, poll/precision; mostly zeros
      for (let i = 36; i < Math.min(48, n); i++) a[i] = (Math.random() * 256) | 0; // transmit timestamp
      break;
    }
    case 'icmp': {
      a[0] = 0x08; a[5] = 0x01; a[7] = 0x01; // echo request, seq 1
      for (let i = 8; i < n; i++) a[i] = 0x61 + ((i - 8) % 26); // abcdef… echo payload
      break;
    }
    default:                                 // tcp / udp / other — opaque
      fillRandom(a, 0, n);
  }
  return a;
}

function shannon(a) {
  const c = new Uint32Array(256);
  for (let i = 0; i < a.length; i++) c[a[i]]++;
  const n = a.length || 1;
  let h = 0;
  for (let i = 0; i < 256; i++) if (c[i]) { const p = c[i] / n; h -= p * Math.log2(p); }
  return h;
}

function bytesToB64(a, m) {
  const L = Math.min(m, a.length);
  let s = '';
  for (let i = 0; i < L; i++) s += String.fromCharCode(a[i]);
  return btoa(s);
}

// Build one `payloads` sample from a generated packet event. Entropy is
// measured over the same ≤96 bytes we ship (matching how the backend reports
// it), so it lands in realistic ranges: TLS ~6.0–6.5, ssh ~5.6, http ~4.9,
// dns/mdns ~3.5, ntp ~1.6 bits/byte.
function makePayload(proto, src, dst, dir, size, ts) {
  const disp = genPayloadBytes(proto, dir, Math.min(size, 96) || 16);
  return {
    ts, src, dst, proto, dir, size,
    bytes: bytesToB64(disp, 96),
    entropy: +shannon(disp).toFixed(2),
  };
}

function sizeFor(proto, inbound) {
  const r = Math.random();
  switch (proto) {
    case 'dns':  return 60 + ((Math.random() * (inbound ? 420 : 160)) | 0);
    case 'mdns': return 80 + ((Math.random() * 260) | 0);
    case 'ntp':  return 76 + ((Math.random() * 20) | 0);
    case 'icmp': return 64 + ((Math.random() * 56) | 0);
    case 'ssh':  return 90 + ((Math.random() * 700) | 0);
    default:
      // web traffic: many MTU-sized frames inbound, small acks outbound
      if (inbound) return r < 0.55 ? 1350 + ((Math.random() * 150) | 0) : 120 + ((Math.random() * 1100) | 0);
      return r < 0.6 ? 60 + ((Math.random() * 220) | 0) : 300 + ((Math.random() * 1100) | 0);
  }
}

export class Sim {
  constructor(onMessage) {
    this.onMessage = onMessage;
    this.running = false;
    this.tickTimer = 0;
    this.statsTimer = 0;
    this.burst = 1;
    this.burstTarget = 1;
    this.startTime = Date.now();

    this.hosts = [];
    const add = (list, lan) => {
      for (const [ip, proto, weight, inBias] of list) {
        this.hosts.push({
          ip, proto, weight, inBias, lan,
          totalBytes: 0, bytesIn: 0, bytesOut: 0, hot: 0,
          flows: {}, // key `${proto}|${dir}` -> flow accumulator
          port: 1024 + ((Math.random() * 60000) | 0),
        });
      }
    };
    add(PUBLIC_HOSTS, false);
    add(LAN_HOSTS, true);
    this.weightSum = this.hosts.reduce((s, h) => s + h.weight, 0);
    this.byIp = new Map(this.hosts.map((h) => [h.ip, h]));
    this.enrichedLate = false; // becomes true when the late host's geo lands
    this.lateTimer = 0;

    // per-second accumulators
    this.accIn = 0; this.accOut = 0; this.accPk = 0;
    this.totalBytes = 0;
  }

  start() {
    if (this.running) return;
    this.running = true;
    this.startTime = Date.now();
    this.enrichedLate = false;
    this.onMessage({
      type: 'hello',
      data: { localIPs: [LOCAL_IP], iface: 'sim0', demo: false },
    });
    // known-host registry: geo where known (the late host is withheld for now)
    this.onMessage({ type: 'hosts', data: this.hosts.map((h) => this._hostRecord(h)) });
    // enrich one host a few seconds late to drive the glide animation
    this.lateTimer = setTimeout(() => {
      if (!this.running) return;
      this.enrichedLate = true;
      this.onMessage({ type: 'host', data: { ip: LATE_GEO_IP, lan: false, ...LATE_GEO } });
    }, 3200);
    this.tickTimer = setInterval(() => this._tick(), 100);
    this.statsTimer = setInterval(() => this._stats(), 1000);
  }

  stop() {
    this.running = false;
    clearInterval(this.tickTimer);
    clearInterval(this.statsTimer);
    clearTimeout(this.lateTimer);
  }

  // Geo lookup honoring the delayed enrichment of the late host.
  _geoFor(ip) {
    if (ip === LATE_GEO_IP) return this.enrichedLate ? LATE_GEO : null;
    return SIM_GEO[ip] || null;
  }

  // Build a `hosts`/`host` registry record: lan flag always, geo when known.
  _hostRecord(h) {
    const rec = { ip: h.ip, lan: h.lan };
    const g = this._geoFor(h.ip);
    if (g) { rec.lat = g.lat; rec.lon = g.lon; rec.country = g.country; rec.city = g.city; rec.rdns = g.rdns; }
    return rec;
  }

  // Accumulate a per-host flow so /api/host has consistent data to return.
  _recordFlow(h, proto, dir, srcPort, dstPort, size, now) {
    const key = proto + '|' + dir;
    let f = h.flows[key];
    if (!f) f = h.flows[key] = { srcPort, dstPort, proto, bytes: 0, packets: 0, dir, lastSeenMs: now };
    f.bytes += size; f.packets++; f.lastSeenMs = now;
    if (dir === 'in') h.bytesIn += size; else h.bytesOut += size;
  }

  // Simulated `GET /api/host?ip=` — mirrors the real endpoint's shape.
  fetchHost(ip) {
    const h = this.byIp.get(ip);
    if (!h) {
      const err = new Error('unknown host'); err.status = 404;
      return Promise.reject(err);
    }
    const flows = Object.keys(h.flows)
      .map((k) => Object.assign({}, h.flows[k]))
      .sort((a, b) => b.bytes - a.bytes)
      .slice(0, 50);
    const rec = { ip: h.ip, lan: h.lan, bytesIn: h.bytesIn, bytesOut: h.bytesOut, flows };
    const g = this._geoFor(ip);
    if (g) { rec.rdns = g.rdns; rec.country = g.country; rec.city = g.city; rec.lat = g.lat; rec.lon = g.lon; }
    return Promise.resolve(rec);
  }

  _pickHost() {
    let x = Math.random() * this.weightSum;
    for (const h of this.hosts) {
      x -= h.weight;
      if (x <= 0) return h;
    }
    return this.hosts[0];
  }

  _tick() {
    // bursty envelope: random-walk toward an occasionally re-rolled target
    if (Math.random() < 0.035) {
      this.burstTarget = Math.random() < 0.3 ? 2.5 + Math.random() * 4 : 0.25 + Math.random() * 1.4;
    }
    this.burst += (this.burstTarget - this.burst) * 0.08;

    // occasionally a host goes "hot" (a download / video burst)
    if (Math.random() < 0.02) {
      const h = this.hosts[(Math.random() * this.hosts.length) | 0];
      if (!h.lan) h.hot = 25 + ((Math.random() * 45) | 0); // ticks
    }

    const events = [];
    const now = Date.now();
    let n = Math.round((3 + Math.random() * 5) * this.burst);
    for (const h of this.hosts) {
      if (h.hot > 0) { h.hot--; n += 3 + ((Math.random() * 5) | 0); }
    }
    if (n > 90) n = 90;

    for (let i = 0; i < n; i++) {
      let h = this._pickHost();
      // bias event selection toward hot hosts
      for (const hh of this.hosts) {
        if (hh.hot > 0 && Math.random() < 0.5) { h = hh; break; }
      }
      const protos = ALT_PROTOS[h.proto] || ['other'];
      const proto = protos[(Math.random() * protos.length) | 0];

      // lateral chatter between LAN hosts, ~4%
      if (h.lan && Math.random() < 0.25) {
        const others = LAN_HOSTS;
        const o = others[(Math.random() * others.length) | 0][0];
        if (o !== h.ip) {
          const size = sizeFor(proto, false);
          events.push({
            ts: now, src: h.ip, dst: o,
            srcPort: h.port, dstPort: 5353,
            proto, size, dir: 'lateral',
          });
          this._recordFlow(h, proto, 'out', h.port, 5353, size, now);
          h.totalBytes += size;
          this.accPk++;
          continue;
        }
      }

      const inbound = Math.random() < h.inBias;
      const size = sizeFor(proto, inbound);
      const wellKnown = proto === 'https' || proto === 'quic' ? 443
        : proto === 'http' ? 80 : proto === 'dns' ? 53 : proto === 'ssh' ? 22
        : proto === 'ntp' ? 123 : proto === 'mdns' ? 5353 : 443;
      const src = inbound ? h.ip : LOCAL_IP;
      const dst = inbound ? LOCAL_IP : h.ip;
      const dir = inbound ? 'in' : 'out';
      events.push({
        ts: now, src, dst,
        srcPort: inbound ? wellKnown : h.port,
        dstPort: inbound ? h.port : wellKnown,
        proto, size, dir,
      });
      this._recordFlow(h, proto, inbound ? 'in' : 'out', h.port, wellKnown, size, now);
      if (inbound) this.accIn += size; else this.accOut += size;
      this.accPk++;
      this.totalBytes += size;
      h.totalBytes += size;
    }

    // Guarantee the late-enriched host is visible (hash-placed) before its
    // geo lands at ~3.2s, so the upgrade animates as a glide rather than a
    // birth already in position.
    if (!this.enrichedLate) {
      const lh = this.byIp.get(LATE_GEO_IP);
      if (lh) {
        const size = sizeFor('quic', true);
        events.push({
          ts: now, src: lh.ip, dst: LOCAL_IP,
          srcPort: 443, dstPort: lh.port,
          proto: 'quic', size, dir: 'in',
        });
        this._recordFlow(lh, 'quic', 'in', lh.port, 443, size, now);
        this.accIn += size; this.accPk++; this.totalBytes += size; lh.totalBytes += size;
      }
    }

    if (events.length) this.onMessage({ type: 'packets', events });

    // Payload batch: ≤4 samples per 100ms. The panel is a *sampler*, so we bias
    // toward protocol diversity (one per distinct proto first) rather than the
    // byte-weighted mix — otherwise the rare-but-interesting protocols (dns,
    // http, ntp, ssh) would almost never surface in the waterfall.
    if (events.length) {
      const samples = [];
      const seen = {};
      const start = (Math.random() * events.length) | 0;
      for (let k = 0; k < events.length && samples.length < 4; k++) {
        const e = events[(start + k) % events.length];
        if (seen[e.proto]) continue;
        seen[e.proto] = 1;
        samples.push(makePayload(e.proto, e.src, e.dst, e.dir, e.size, e.ts));
      }
      // top up with a couple of extra (proto repeats allowed) to keep it lively
      for (let k = 0; k < events.length && samples.length < 4; k++) {
        const e = events[(start + k) % events.length];
        if (Math.random() < 0.5) samples.push(makePayload(e.proto, e.src, e.dst, e.dir, e.size, e.ts));
      }
      if (samples.length) this.onMessage({ type: 'payloads', samples });
    }
  }

  _stats() {
    const talkers = this.hosts
      .filter((h) => h.totalBytes > 0)
      .sort((a, b) => b.totalBytes - a.totalBytes)
      .slice(0, 8)
      .map((h) => ({ ip: h.ip, bytes: h.totalBytes, proto: h.proto }));
    const active = this.hosts.filter((h) => h.totalBytes > 0).length;
    this.onMessage({
      type: 'stats',
      data: {
        bytesInPerSec: this.accIn,
        bytesOutPerSec: this.accOut,
        packetsPerSec: this.accPk,
        activeFlows: active + ((Math.random() * 6) | 0),
        totalBytes: this.totalBytes,
        uptimeSec: Math.round((Date.now() - this.startTime) / 1000),
        iface: 'sim0',
        demo: false,
        topTalkers: talkers,
      },
    });
    this.accIn = 0; this.accOut = 0; this.accPk = 0;
  }
}
