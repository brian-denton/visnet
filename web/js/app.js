// VisNet — Traffic Mandala. Main orchestrator: host ring layout, comet
// particle pool (SoA, zero allocation in the frame loop), pulse/sweep
// animation, WebSocket wiring with sim fallback, hover picking.

import { Renderer, FLOATS_PER_POINT } from './gl.js';
import { HUD } from './hud.js';
import { DataStream } from './stream.js';
import { Net } from './net.js';
import { Sim } from './sim.js';
import { PI2, fnv1a, isLan, protoColor } from './util.js';

// ---------------------------------------------------------------- constants

const RINGS = [0.34, 0.60, 0.76, 0.92]; // world radii: LAN + 3 public rings
const HOST_TTL_MS = 30000;              // silence before a node disappears
const HOST_FADE_MS = 6000;              // fade-out window at end of TTL
const MAX_PARTICLES = 1600;
const TRAIL = 15;                       // trail samples per comet
const TRAIL_DT = 0.015;                 // seconds between trail samples
const MAX_HOST_POINTS = 768;
const MAX_POINTS = MAX_PARTICLES * (TRAIL + 1) + MAX_HOST_POINTS;
const SPAWN_BUDGET_PER_FRAME = 140;     // comet spawns; bytes always counted

// ---------------------------------------------------------------- setup

const canvas = document.getElementById('scene');
const renderer = new Renderer(canvas, MAX_POINTS);
const hud = new HUD();
const stream = new DataStream();

window.addEventListener('resize', () => renderer.resize());

// ---------------------------------------------------------------- hosts

const hosts = new Map();    // ip -> live host render record
const hostInfo = new Map(); // ip -> known metadata {rdns,country,city,lat,lon,geo,lan}
const localIPs = new Set();
const GEO_JITTER = (4 * Math.PI) / 180; // ±4° deterministic spread
const GLIDE_MS = 1200;

// Longitude -> mandala angle: lon 0 at 12 o'clock, increasing eastward
// clockwise (a stylized top-down globe). |lat| picks the outer ring band.
function geoPlacement(hash, lat, lon) {
  let angle = Math.PI / 2 - (lon / 180) * Math.PI;
  angle += (((hash % 1000) / 1000) - 0.5) * 2 * GEO_JITTER; // ±4° jitter
  const al = Math.abs(lat);
  const ring = al < 25 ? 1 : al < 55 ? 2 : 3;
  const radius = RINGS[ring] + ((((hash >>> 16) % 100) / 100) - 0.5) * 0.03;
  return { angle, radius };
}

// Placement for a host given its hash and (optional) known metadata. LAN
// always sits on the inner ring; geo hosts use longitude; the rest use hash.
function placement(ip, hash, lan, meta) {
  if (lan) {
    const angle = ((hash % 3600) / 3600) * PI2;
    return { angle, radius: RINGS[0] + ((((hash >>> 16) % 100) / 100) - 0.5) * 0.045 };
  }
  if (meta && meta.geo) return geoPlacement(hash, meta.lat, meta.lon);
  const angle = ((hash % 3600) / 3600) * PI2;
  const ring = 1 + ((hash >>> 8) % 3);
  return { angle, radius: RINGS[ring] + ((((hash >>> 16) % 100) / 100) - 0.5) * 0.045 };
}

function getHost(ip, proto) {
  let h = hosts.get(ip);
  if (h) return h;
  const hash = fnv1a(ip);
  const meta = hostInfo.get(ip);
  const lan = meta && meta.lan !== undefined ? meta.lan : isLan(ip);
  const p = placement(ip, hash, lan, meta);
  const c = protoColor(proto);
  h = {
    ip, hash, lan, angle: p.angle, radius: p.radius,
    x: Math.cos(p.angle) * p.radius,
    y: Math.sin(p.angle) * p.radius,
    geo: !!(meta && meta.geo),
    glide: null,    // { fromA, dA, fromR, toR, t0 } while animating placement
    phase: (hash % 628) / 100,
    bytes: 0,       // total bytes seen
    rate: 0,        // decaying bytes/s estimate
    lastSeen: performance.now(),
    proto: proto || 'other',
    r: c[0], g: c[1], b: c[2],
    birth: performance.now(),
    rdns: meta && meta.rdns, country: meta && meta.country, city: meta && meta.city,
  };
  hosts.set(ip, h);
  return h;
}

// Merge registry/discovery metadata for a host. If the host is already visible
// and this upgrades a hash-placed node to a geo position, glide it over ~1.2s.
function applyHostInfo(info, allowGlide) {
  if (!info || !info.ip) return;
  const prev = hostInfo.get(info.ip) || {};
  const meta = {
    rdns: info.rdns !== undefined ? info.rdns : prev.rdns,
    country: info.country !== undefined ? info.country : prev.country,
    city: info.city !== undefined ? info.city : prev.city,
    lat: info.lat !== undefined ? info.lat : prev.lat,
    lon: info.lon !== undefined ? info.lon : prev.lon,
    lan: info.lan !== undefined ? info.lan : prev.lan,
  };
  meta.geo = typeof meta.lat === 'number' && typeof meta.lon === 'number';
  hostInfo.set(info.ip, meta);

  const h = hosts.get(info.ip);
  if (!h) return; // not yet visible; placement applied when it first appears
  h.rdns = meta.rdns; h.country = meta.country; h.city = meta.city;
  if (meta.lan !== undefined) h.lan = meta.lan;
  if (h.lan) return; // LAN stays on the inner ring regardless of geo
  if (!meta.geo || h.geo) return; // nothing to upgrade
  const p = geoPlacement(h.hash, meta.lat, meta.lon);
  h.geo = true;
  if (allowGlide) {
    let dA = p.angle - h.angle;
    while (dA > Math.PI) dA -= PI2;
    while (dA < -Math.PI) dA += PI2;
    h.glide = { fromA: h.angle, dA, fromR: h.radius, toR: p.radius, t0: performance.now() };
  } else {
    h.angle = p.angle; h.radius = p.radius;
    h.x = Math.cos(p.angle) * p.radius;
    h.y = Math.sin(p.angle) * p.radius;
  }
}

function touchHost(h, size, proto) {
  h.lastSeen = performance.now();
  h.bytes += size;
  h.rate += size;
  if (proto && proto !== h.proto) {
    h.proto = proto;
    const c = protoColor(proto);
    // drift node color toward the latest protocol
    h.r += (c[0] - h.r) * 0.25;
    h.g += (c[1] - h.g) * 0.25;
    h.b += (c[2] - h.b) * 0.25;
  }
}

// ---------------------------------------------------------------- particles

// Structure-of-arrays comet pool — preallocated, no GC pressure.
const pAx = new Float32Array(MAX_PARTICLES), pAy = new Float32Array(MAX_PARTICLES);
const pCx = new Float32Array(MAX_PARTICLES), pCy = new Float32Array(MAX_PARTICLES);
const pBx = new Float32Array(MAX_PARTICLES), pBy = new Float32Array(MAX_PARTICLES);
const pT  = new Float32Array(MAX_PARTICLES);
const pInv = new Float32Array(MAX_PARTICLES); // 1 / duration
const pSz = new Float32Array(MAX_PARTICLES);
const pR = new Float32Array(MAX_PARTICLES), pG = new Float32Array(MAX_PARTICLES), pB = new Float32Array(MAX_PARTICLES);
let pN = 0;

function spawnComet(ax, ay, bx, by, pktSize, proto) {
  if (pN >= MAX_PARTICLES) return;
  const i = pN++;
  const dx = bx - ax, dy = by - ay;
  const dist = Math.sqrt(dx * dx + dy * dy) || 0.001;
  // control point: midpoint pushed sideways for a gentle arc
  const bend = dist * (0.12 + Math.random() * 0.18) * (Math.random() < 0.5 ? 1 : -1);
  pAx[i] = ax; pAy[i] = ay;
  pBx[i] = bx; pBy[i] = by;
  pCx[i] = (ax + bx) * 0.5 + (-dy / dist) * bend;
  pCy[i] = (ay + by) * 0.5 + (dx / dist) * bend;
  pT[i] = 0;
  const dur = 0.55 + dist * 0.55 + Math.random() * 0.35;
  pInv[i] = 1 / dur;
  // head size from packet size, log-ish scale, css px
  let s = Math.log(1 + pktSize / 90) * 2.1;
  if (s < 1.6) s = 1.6; else if (s > 9) s = 9;
  pSz[i] = s;
  const c = protoColor(proto);
  pR[i] = c[0]; pG[i] = c[1]; pB[i] = c[2];
}

function killParticle(i) {
  const j = --pN;
  if (i !== j) {
    pAx[i] = pAx[j]; pAy[i] = pAy[j];
    pCx[i] = pCx[j]; pCy[i] = pCy[j];
    pBx[i] = pBx[j]; pBy[i] = pBy[j];
    pT[i] = pT[j]; pInv[i] = pInv[j]; pSz[i] = pSz[j];
    pR[i] = pR[j]; pG[i] = pG[j]; pB[i] = pB[j];
  }
}

// ---------------------------------------------------------------- traffic in

let spawnBudget = SPAWN_BUDGET_PER_FRAME;
let accumPackets = 0;   // local pps estimate feed
let accumBytes = 0;
let ppsEma = 0;
let bpsEma = 0;

function handleEvent(ev) {
  accumPackets++;
  accumBytes += ev.size || 0;
  const size = ev.size || 100;
  const proto = ev.proto || 'other';

  if (ev.dir === 'lateral') {
    if (!ev.src || !ev.dst) return;
    const a = getHost(ev.src, proto);
    const b = getHost(ev.dst, proto);
    touchHost(a, size * 0.5, proto);
    touchHost(b, size * 0.5, proto);
    if (spawnBudget-- > 0) spawnComet(a.x, a.y, b.x, b.y, size, proto);
    return;
  }

  const remoteIP = ev.dir === 'in' ? ev.src : ev.dst;
  if (!remoteIP || localIPs.has(remoteIP)) return;
  const h = getHost(remoteIP, proto);
  touchHost(h, size, proto);
  if (spawnBudget-- > 0) {
    // tiny jitter at the core so streams don't overlap into one line
    const jx = (Math.random() - 0.5) * 0.03;
    const jy = (Math.random() - 0.5) * 0.03;
    if (ev.dir === 'in') spawnComet(h.x, h.y, jx, jy, size, proto);
    else spawnComet(jx, jy, h.x, h.y, size, proto);
  }
}

function onMessage(msg) {
  if (!msg || !msg.type) return;
  if (msg.type === 'packets') {
    const evs = msg.events;
    if (evs) for (let i = 0; i < evs.length; i++) handleEvent(evs[i]);
  } else if (msg.type === 'payloads') {
    stream.pushBatch(msg.samples);
  } else if (msg.type === 'stats') {
    hud.setStats(msg.data || {});
  } else if (msg.type === 'hosts') {
    const arr = msg.data;
    if (arr) for (let i = 0; i < arr.length; i++) applyHostInfo(arr[i], false);
  } else if (msg.type === 'host') {
    applyHostInfo(msg.data, true); // glide if it upgrades a visible node
  } else if (msg.type === 'hello') {
    const d = msg.data || {};
    localIPs.clear();
    if (d.localIPs) for (const ip of d.localIPs) localIPs.add(ip);
    hud.setHello(d, simActive);
  }
}

// ---------------------------------------------------------------- data source

const params = new URLSearchParams(location.search);
const forceSim = params.get('sim') === '1';
const sim = new Sim(onMessage);
let simActive = false;
let net = null;

function startSim() {
  if (simActive) return;
  simActive = true;
  sim.start();
  hud.setSimBadge(true);
  hud.setConn('sim');
}

function stopSim() {
  if (!simActive) return;
  simActive = false;
  sim.stop();
  hud.setSimBadge(false);
}

if (forceSim) {
  startSim();
} else {
  net = new Net({
    onMessage,
    onState: (state) => {
      if (state === 'connected') {
        stopSim();
        hud.setConn('connected');
      } else if (state === 'failed') {
        startSim(); // keeps probing in the background
      } else if (!simActive) {
        hud.setConn(state);
      }
    },
  });
  net.start();
}

// ---------------------------------------------------------------- hover pick

let mouseX = -1, mouseY = -1, mouseIn = false;
window.addEventListener('mousemove', (e) => { mouseX = e.clientX; mouseY = e.clientY; mouseIn = true; });
window.addEventListener('mouseleave', () => { mouseIn = false; });

let hoverHost = null;
let tooltipClock = 0;

function pickHostAt(px, py, r2) {
  const cx = renderer.cssW * 0.5, cy = renderer.cssH * 0.5;
  const s = renderer.cssScale;
  let best = null, bestD2 = r2;
  for (const h of hosts.values()) {
    const sx = cx + h.x * s;
    const sy = cy - h.y * s;
    const dx = sx - px, dy = sy - py;
    const d2 = dx * dx + dy * dy;
    if (d2 < bestD2) { bestD2 = d2; best = h; }
  }
  return best;
}

function pickHost() {
  if (!mouseIn) return null;
  return pickHostAt(mouseX, mouseY, 18 * 18); // px radius
}

// ---------------------------------------------------------------- inspector

const dataSource = {
  // Ask the active source for host detail; resolves JSON, rejects with .status.
  fetchHost(ip) {
    if (simActive) return sim.fetchHost(ip);
    if (net) return net.fetchHost(ip);
    const err = new Error('no data source'); err.status = 0;
    return Promise.reject(err);
  },
};

let selectedIP = null;
let inspectorTimer = 0;

function refreshInspector() {
  const ip = selectedIP;
  if (!ip) return;
  dataSource.fetchHost(ip).then((info) => {
    if (ip !== selectedIP) return;
    hud.updateInspector(info);
  }).catch((err) => {
    if (ip !== selectedIP) return;
    if (err && err.status === 404) {
      hud.inspectorExpired();
      clearInterval(inspectorTimer);
      inspectorTimer = 0;
    }
  });
}

function openInspector(h) {
  selectedIP = h.ip;
  hud.showInspector(h);
  clearInterval(inspectorTimer);
  refreshInspector();
  inspectorTimer = setInterval(refreshInspector, 2000);
}

function closeInspector() {
  if (!selectedIP) return;
  selectedIP = null;
  clearInterval(inspectorTimer);
  inspectorTimer = 0;
  hud.hideInspector();
}

hud.onInspectorClose = closeInspector;

canvas.addEventListener('click', (e) => {
  const h = pickHostAt(e.clientX, e.clientY, 20 * 20);
  if (h) openInspector(h);
});

window.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') closeInspector();
});

// ---------------------------------------------------------------- frame loop

const verts = new Float32Array(MAX_POINTS * FLOATS_PER_POINT);
let lastT = performance.now() / 1000;
let pulsePhase = 0;
const toRemove = [];

function frame(nowMs) {
  step(nowMs);
  requestAnimationFrame(frame);
}

function step(nowMs) {
  // catch missed resize events (e.g. page loaded in a hidden/zero-size tab)
  if (window.innerWidth > 0 &&
      (renderer.cssW !== window.innerWidth || renderer.cssH !== window.innerHeight)) {
    renderer.resize();
  }
  const t = nowMs / 1000;
  let dt = t - lastT;
  lastT = t;
  if (dt > 0.1) dt = 0.1;
  if (dt <= 0) dt = 0.0001;

  spawnBudget = SPAWN_BUDGET_PER_FRAME;

  // local pps / bps EMAs (drive the core's breathing)
  const instPps = accumPackets / dt;
  const instBps = accumBytes / dt;
  accumPackets = 0; accumBytes = 0;
  const ek = Math.min(1, dt * 1.6);
  ppsEma += (instPps - ppsEma) * ek;
  bpsEma += (instBps - bpsEma) * ek;

  // core breathing: rate rises with packets/s, brightness with throughput
  pulsePhase += dt * PI2 * (0.35 + Math.min(ppsEma / 45, 1.4));
  const pulse = (0.72 + 0.30 * Math.sin(pulsePhase)) *
    (0.75 + Math.min(bpsEma / 2500000, 0.55));

  // ---- update hosts (decay rates, expire silent ones)
  const now = nowMs;
  const rateDecay = Math.exp(-dt / 2.2);
  toRemove.length = 0;
  for (const h of hosts.values()) {
    h.rate *= rateDecay;
    if (now - h.lastSeen > HOST_TTL_MS) toRemove.push(h.ip);
    // ease-in-out glide to a freshly-enriched geo position
    const gl = h.glide;
    if (gl) {
      let p = (now - gl.t0) / GLIDE_MS;
      if (p >= 1) { p = 1; h.glide = null; }
      const e = p < 0.5 ? 2 * p * p : 1 - (-2 * p + 2) * (-2 * p + 2) / 2;
      h.angle = gl.fromA + gl.dA * e;
      h.radius = gl.fromR + (gl.toR - gl.fromR) * e;
      h.x = Math.cos(h.angle) * h.radius;
      h.y = Math.sin(h.angle) * h.radius;
    }
  }
  for (let i = 0; i < toRemove.length; i++) hosts.delete(toRemove[i]);

  // ---- update particles
  for (let i = 0; i < pN;) {
    pT[i] += dt * pInv[i];
    if (pT[i] >= 1 + TRAIL * TRAIL_DT * pInv[i]) killParticle(i);
    else i++;
  }

  // ---- fill the point buffer: hosts first, then comets
  let vi = 0;
  const V = verts;
  const maxSz = renderer.maxPointSizeCss;
  let hostCount = 0;

  for (const h of hosts.values()) {
    if (hostCount++ >= MAX_HOST_POINTS) break;
    const age = now - h.lastSeen;
    let fade = 1;
    if (age > HOST_TTL_MS - HOST_FADE_MS) fade = (HOST_TTL_MS - age) / HOST_FADE_MS;
    if (fade <= 0) continue;
    const born = Math.min(1, (now - h.birth) / 450); // pop-in
    // activity 0..1 from decaying byte rate
    let act = Math.log(1 + h.rate / 400) / 4.2;
    if (act > 1) act = 1;
    const breathe = 0.92 + 0.08 * Math.sin(t * 2.1 + h.phase);
    let size = (5.5 + 11 * act) * breathe * born;
    if (size > maxSz) size = maxSz;
    const alpha = (0.30 + 0.85 * act) * fade * born;
    // selection highlight: a soft pulsing halo drawn within the same batch
    if (h.ip === selectedIP && hostCount < MAX_HOST_POINTS) {
      let hz = size * 2.3 + 9;
      if (hz > maxSz) hz = maxSz;
      const ha = (0.12 + 0.10 * (0.5 + 0.5 * Math.sin(t * 3.2))) * fade * born;
      V[vi++] = h.x; V[vi++] = h.y; V[vi++] = hz;
      V[vi++] = 0.62; V[vi++] = 0.86; V[vi++] = 1.0; V[vi++] = ha;
      hostCount++;
    }
    V[vi++] = h.x; V[vi++] = h.y; V[vi++] = size;
    V[vi++] = h.r; V[vi++] = h.g; V[vi++] = h.b; V[vi++] = alpha;
  }

  const trailLimit = MAX_POINTS - 2;
  for (let i = 0; i < pN; i++) {
    const tt0 = pT[i];
    const step = TRAIL_DT * pInv[i];
    const ax = pAx[i], ay = pAy[i], cx = pCx[i], cy = pCy[i], bx = pBx[i], by = pBy[i];
    const headSz = pSz[i];
    const r = pR[i], g = pG[i], b = pB[i];
    for (let k = 0; k <= TRAIL; k++) {
      const tk = tt0 - k * step;
      if (tk < 0) break;
      if (tk > 1) continue; // this sample already arrived
      // per-sample envelope: quick ramp-in, collapse at arrival
      let env = 1;
      if (tk < 0.07) env = tk / 0.07;
      else if (tk > 0.9) env = (1 - tk) / 0.1;
      const u = 1 - tk;
      const w0 = u * u, w1 = 2 * u * tk, w2 = tk * tk;
      const x = w0 * ax + w1 * cx + w2 * bx;
      const y = w0 * ay + w1 * cy + w2 * by;
      const falloff = k === 0 ? 1 : 1 - k / (TRAIL + 1);
      let size = k === 0 ? headSz : headSz * (0.45 + 0.5 * falloff);
      if (size > maxSz) size = maxSz;
      const alpha = env * (k === 0 ? 1 : 0.30 * falloff * falloff);
      if (vi >= trailLimit * FLOATS_PER_POINT) break;
      V[vi++] = x; V[vi++] = y; V[vi++] = size;
      V[vi++] = r; V[vi++] = g; V[vi++] = b; V[vi++] = alpha;
    }
  }

  renderer.render(t, (t * 0.45) % PI2, pulse, verts, vi / FLOATS_PER_POINT);

  // ---- HUD + tooltip
  hud.tick(dt);
  tooltipClock += dt;
  if (tooltipClock >= 0.08) {
    tooltipClock = 0;
    const h = pickHost();
    if (h) {
      hoverHost = h;
      hud.showTooltip(h, mouseX, mouseY);
    } else if (hoverHost) {
      hoverHost = null;
      hud.hideTooltip();
    }
  }
}

requestAnimationFrame(frame);

// lightweight introspection hook (debug/console only, unused by the app)
window.__stream = stream;
window.__visnet = {
  stats: () => ({
    hosts: hosts.size,
    particles: pN,
    ppsEma: Math.round(ppsEma),
    simActive,
  }),
  // screen position of a host (by ip, else the busiest) — hover/click testing
  hostPos: (ip) => {
    let h = ip ? hosts.get(ip) : null;
    if (!h && !ip) for (const c of hosts.values()) if (!h || c.rate > h.rate) h = c;
    if (!h) return null;
    return {
      ip: h.ip,
      x: renderer.cssW * 0.5 + h.x * renderer.cssScale,
      y: renderer.cssH * 0.5 - h.y * renderer.cssScale,
      geo: h.geo, gliding: !!h.glide,
    };
  },
  step: (nowMs) => step(nowMs),
  // synchronous perf probe: floods the pool, then times real frames
  bench: (frames = 120, load = 700) => {
    const hs = Array.from(hosts.values());
    for (let i = 0; i < load && hs.length; i++) {
      const h = hs[i % hs.length];
      if (i % 2) spawnComet(h.x, h.y, 0, 0, 400 + Math.random() * 1200, h.proto);
      else spawnComet(0, 0, h.x, h.y, 400 + Math.random() * 1200, h.proto);
    }
    const live = pN;
    let now = performance.now();
    const t0 = now;
    for (let i = 0; i < frames; i++) { now += 16.7; step(now); }
    const ms = (performance.now() - t0) / frames;
    return { msPerFrame: +ms.toFixed(3), particlesAtStart: live };
  },
};
