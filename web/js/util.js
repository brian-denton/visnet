// Shared helpers: hashing, LAN detection, protocol palette, formatting.

export const PI2 = Math.PI * 2;

// FNV-1a 32-bit — stable hash for IP -> angle placement.
export function fnv1a(str) {
  let h = 0x811c9dc5;
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return h >>> 0;
}

// LAN / link-local / multicast / broadcast detection.
export function isLan(ip) {
  if (!ip) return true;
  if (ip.indexOf(':') !== -1) {
    const low = ip.toLowerCase();
    return low.startsWith('fe80') || low.startsWith('ff') || low === '::1';
  }
  const parts = ip.split('.');
  const a = +parts[0], b = +parts[1];
  if (a === 10 || a === 127) return true;
  if (a === 192 && b === 168) return true;
  if (a === 169 && b === 254) return true;
  if (a === 172 && b >= 16 && b <= 31) return true;
  if (a >= 224 && a <= 239) return true; // multicast
  if (a === 255) return true;            // broadcast
  if (parts[3] === '255') return true;   // subnet broadcast
  return false;
}

// Neon-on-dark protocol palette (linear-ish RGB in 0..1).
export const PROTO_COLORS = {
  https: [0.20, 0.88, 0.96], // cyan
  http:  [1.00, 0.72, 0.28], // amber
  dns:   [0.66, 0.55, 1.00], // violet
  quic:  [0.18, 0.90, 0.76], // teal
  ssh:   [0.32, 0.90, 0.48], // green
  icmp:  [1.00, 0.36, 0.48], // red/pink
  mdns:  [0.44, 0.57, 0.80], // muted blue
  ntp:   [0.35, 0.48, 0.68], // muted steel blue
  tcp:   [0.58, 0.64, 0.74], // neutral slate
  udp:   [0.50, 0.61, 0.78], // neutral blue-gray
  other: [0.42, 0.46, 0.55], // dim gray
};

export const PROTO_ORDER = ['https', 'http', 'dns', 'quic', 'ssh', 'icmp', 'mdns', 'ntp', 'tcp', 'udp', 'other'];

export function protoColor(proto) {
  return PROTO_COLORS[proto] || PROTO_COLORS.other;
}

export function protoCSS(proto) {
  const c = protoColor(proto);
  return `rgb(${Math.round(c[0] * 255)},${Math.round(c[1] * 255)},${Math.round(c[2] * 255)})`;
}

const KB = 1024, MB = 1048576, GB = 1073741824;

export function fmtBytes(n) {
  if (!isFinite(n) || n < 0) n = 0;
  if (n < KB) return Math.round(n) + ' B';
  if (n < MB) return (n / KB).toFixed(n < 10 * KB ? 1 : 0) + ' KB';
  if (n < GB) return (n / MB).toFixed(n < 10 * MB ? 2 : 1) + ' MB';
  return (n / GB).toFixed(2) + ' GB';
}

export function fmtRate(n) {
  return fmtBytes(n) + '/s';
}

export function fmtInt(n) {
  n = Math.round(n);
  if (n >= 10000) return (n / 1000).toFixed(1) + 'k';
  return String(n);
}

// Compact relative time from a millisecond age (now - lastSeen).
export function fmtAgo(ageMs) {
  if (!isFinite(ageMs) || ageMs < 0) ageMs = 0;
  const s = ageMs / 1000;
  if (s < 1) return 'now';
  if (s < 60) return Math.floor(s) + 's ago';
  if (s < 3600) return Math.floor(s / 60) + 'm ago';
  if (s < 86400) return Math.floor(s / 3600) + 'h ago';
  return Math.floor(s / 86400) + 'd ago';
}
