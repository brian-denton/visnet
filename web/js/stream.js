// DATA STREAM panel — a live payload waterfall drawn on a dedicated Canvas 2D
// surface (kept off the WebGL scene entirely). Each `payloads` sample becomes
// one row: direction glyph + protocol chip + src→dst on the left, the first
// ≤96 payload bytes as a colored cell strip in the middle, an entropy meter on
// the right. A hex+ASCII inspector line below tracks the newest row and freezes
// on hover. Samples land in a preallocated ring (no per-frame allocations); the
// canvas repaints only when new rows arrive or hover/scroll/size state changes.

import { protoColor, protoCSS } from './util.js';

const CAP = 120;          // ring capacity (rows retained)
const MAXB = 96;          // bytes retained per row
const ROW_H = 16;         // css px per waterfall row
const STORE_KEY = 'visnet.stream.collapsed';
// Shannon entropy over a ≤96-byte sample is bounded by log2(96) ≈ 6.585 b/B, so
// encrypted traffic tops out near ~6.4, not 8. Normalize the meter / hot-color
// thresholds against this practical ceiling so TLS rows peg the meter.
const ENT_MAX = 6.6;

// ---- cool→hot byte ramp (0..255 -> rgb), precomputed once -----------------
const RAMP_STOPS = [
  [0.00,  30,  64, 150], // deep blue  (0x00 region)
  [0.22,  34, 150, 196], // cyan
  [0.45,  42, 202, 150], // teal-green (printable ascii lands around here)
  [0.66, 150, 210, 110], // green-yellow
  [0.80, 232, 196,  74], // amber
  [0.90, 240, 122,  62], // orange
  [1.00, 250,  74, 176], // hot magenta (0xFF region)
];
const RAMP_R = new Uint8Array(256);
const RAMP_G = new Uint8Array(256);
const RAMP_B = new Uint8Array(256);
(function buildRamp() {
  for (let v = 0; v < 256; v++) {
    const t = v / 255;
    let a = RAMP_STOPS[0], b = RAMP_STOPS[RAMP_STOPS.length - 1];
    for (let i = 0; i < RAMP_STOPS.length - 1; i++) {
      if (t >= RAMP_STOPS[i][0] && t <= RAMP_STOPS[i + 1][0]) { a = RAMP_STOPS[i]; b = RAMP_STOPS[i + 1]; break; }
    }
    const span = b[0] - a[0] || 1;
    const f = (t - a[0]) / span;
    RAMP_R[v] = (a[1] + (b[1] - a[1]) * f) | 0;
    RAMP_G[v] = (a[2] + (b[2] - a[2]) * f) | 0;
    RAMP_B[v] = (a[3] + (b[3] - a[3]) * f) | 0;
  }
})();

function printable(v) { return v >= 0x20 && v <= 0x7e; }

export class DataStream {
  constructor() {
    this.el = {
      root: document.getElementById('stream'),
      canvas: document.getElementById('streamCanvas'),
      strip: document.getElementById('streamStrip'),
      hex: document.getElementById('streamHex'),
      rate: document.getElementById('streamRate'),
      pause: document.getElementById('streamPause'),
      collapse: document.getElementById('streamCollapse'),
    };
    this.ctx = this.el.canvas.getContext('2d');
    this.stripCtx = this.el.strip.getContext('2d');

    // ---- ring buffer (preallocated, zero per-frame allocation) ----
    this.bytes = new Uint8Array(CAP * MAXB); // row r occupies [r*MAXB, r*MAXB+len)
    this.len = new Uint8Array(CAP);
    this.ent = new Float32Array(CAP);
    this.proto = new Array(CAP).fill('other');
    this.src = new Array(CAP).fill('');
    this.dst = new Array(CAP).fill('');
    this.dir = new Array(CAP).fill('in');
    this.pr = new Float32Array(CAP);         // cached proto color 0..1
    this.pg = new Float32Array(CAP);
    this.pb = new Float32Array(CAP);
    this.count = 0;                          // monotonic total rows pushed

    // ---- view/interaction state ----
    this.paused = false;
    this.pauseCount = 0;
    this.hoverActive = false;
    this.hoverCount = 0;                     // view snapshot frozen while hovering
    this.hoverAbs = -1;                      // 1-based absolute row under cursor
    this.dpr = 1;
    this.cssW = 0; this.cssH = 0;
    this.rows = 0;                           // visible waterfall rows
    this._drawScheduled = false;

    // ---- rate counter ----
    this.rateAccum = 0;

    this._initCollapse();
    this._wire();
    this.resize();

    this._rateTimer = setInterval(() => {
      this.el.rate.textContent = this.rateAccum;
      this.rateAccum = 0;
    }, 1000);
  }

  // ---------------------------------------------------------------- setup
  _initCollapse() {
    let collapsed;
    const stored = localStorage.getItem(STORE_KEY);
    if (stored === '1') collapsed = true;
    else if (stored === '0') collapsed = false;
    else collapsed = window.innerWidth < 860; // default: collapsed on narrow screens
    this.collapsed = collapsed;
    document.body.classList.toggle('stream-collapsed', collapsed);
    this.el.collapse.setAttribute('aria-expanded', String(!collapsed));
  }

  _wire() {
    this.el.pause.addEventListener('click', () => this._togglePause());
    this.el.collapse.addEventListener('click', () => this._toggleCollapse());

    const cv = this.el.canvas;
    cv.addEventListener('mousemove', (e) => this._onHover(e));
    cv.addEventListener('mouseleave', () => this._onHoverEnd());

    window.addEventListener('resize', () => this.resize());
  }

  _togglePause() {
    this.paused = !this.paused;
    if (this.paused) this.pauseCount = this.count;
    this.el.pause.setAttribute('aria-pressed', String(this.paused));
    this.el.pause.querySelector('.stream-btn-lbl').textContent = this.paused ? 'resume' : 'pause';
    this._scheduleDraw();
  }

  _toggleCollapse() {
    this.collapsed = !this.collapsed;
    document.body.classList.toggle('stream-collapsed', this.collapsed);
    this.el.collapse.setAttribute('aria-expanded', String(!this.collapsed));
    localStorage.setItem(STORE_KEY, this.collapsed ? '1' : '0');
    // height transition changes canvas box; resize after it settles + immediately
    this.resize();
    setTimeout(() => this.resize(), 320);
  }

  // ---------------------------------------------------------------- data in
  // Accepts a `payloads` message's `samples` array.
  pushBatch(samples) {
    if (!samples || !samples.length) return;
    for (let i = 0; i < samples.length; i++) this._push(samples[i]);
    this._scheduleDraw();
  }

  _push(s) {
    if (!s) return;
    const slot = this.count % CAP;
    const base = slot * MAXB;
    // decode base64 once into the ring row
    let n = 0;
    if (s.bytes) {
      try {
        const bin = atob(s.bytes);
        n = Math.min(bin.length, MAXB);
        for (let i = 0; i < n; i++) this.bytes[base + i] = bin.charCodeAt(i) & 0xff;
      } catch (e) { n = 0; }
    }
    this.len[slot] = n;
    this.ent[slot] = typeof s.entropy === 'number' ? s.entropy : 0;
    const proto = s.proto || 'other';
    this.proto[slot] = proto;
    this.src[slot] = s.src || '';
    this.dst[slot] = s.dst || '';
    this.dir[slot] = s.dir || 'in';
    const c = protoColor(proto);
    this.pr[slot] = c[0]; this.pg[slot] = c[1]; this.pb[slot] = c[2];
    this.count++;
    this.rateAccum++;
  }

  // ---------------------------------------------------------------- sizing
  resize() {
    this.dpr = Math.min(window.devicePixelRatio || 1, 2);
    this._sizeCanvas(this.el.canvas, this.ctx);
    this._sizeCanvas(this.el.strip, this.stripCtx);
    this.cssW = this.el.canvas.clientWidth;
    this.cssH = this.el.canvas.clientHeight;
    this.rows = Math.max(0, Math.floor(this.cssH / ROW_H));
    // left gutter scales down on narrow panels; right gutter holds the meter
    this.gutterL = Math.max(120, Math.min(230, this.cssW * 0.4));
    this.gutterR = 72;
    this._draw();
  }

  _sizeCanvas(canvas, ctx) {
    const w = canvas.clientWidth, h = canvas.clientHeight;
    const dw = Math.max(1, Math.round(w * this.dpr));
    const dh = Math.max(1, Math.round(h * this.dpr));
    if (canvas.width !== dw || canvas.height !== dh) {
      canvas.width = dw; canvas.height = dh;
    }
    ctx.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
  }

  // ---------------------------------------------------------------- hover
  _onHover(e) {
    if (this.collapsed || this.rows === 0) return;
    if (!this.hoverActive) {
      this.hoverActive = true;
      this.hoverCount = this.paused ? this.pauseCount : this.count;
    }
    const rect = this.el.canvas.getBoundingClientRect();
    const y = e.clientY - rect.top;
    const r = Math.floor((this.cssH - y) / ROW_H); // 0 = bottom (newest)
    const abs = this.hoverCount - r;                // 1-based row number
    const minAbs = Math.max(1, this.count - CAP + 1);
    this.hoverAbs = (r >= 0 && abs >= minAbs && abs <= this.hoverCount) ? abs : -1;
    this._scheduleDraw();
  }

  _onHoverEnd() {
    if (!this.hoverActive) return;
    this.hoverActive = false;
    this.hoverAbs = -1;
    this._scheduleDraw();
  }

  _viewCount() {
    if (this.hoverActive) return this.hoverCount;
    if (this.paused) return this.pauseCount;
    return this.count;
  }

  // ---------------------------------------------------------------- render
  _scheduleDraw() {
    if (this._drawScheduled) return;
    this._drawScheduled = true;
    requestAnimationFrame(() => { this._drawScheduled = false; this._draw(); });
  }

  _draw() {
    if (this.collapsed) { this._drawStrip(); this._updateHex(); return; }
    const ctx = this.ctx;
    const W = this.cssW, H = this.cssH;
    if (W <= 0 || H <= 0) return;
    ctx.clearRect(0, 0, W, H);

    const view = this._viewCount();
    const minAbs = Math.max(1, this.count - CAP + 1);
    const bodyX = this.gutterL;
    const bodyW = Math.max(1, W - this.gutterL - this.gutterR);
    const cellW = bodyW / MAXB;

    for (let r = 0; r < this.rows; r++) {
      const abs = view - r;             // absolute row number for this line
      if (abs < minAbs || abs < 1) break;
      const slot = (abs - 1) % CAP;
      const yTop = H - (r + 1) * ROW_H;
      const hovered = this.hoverActive && abs === this.hoverAbs;
      this._drawRow(ctx, slot, yTop, bodyX, bodyW, cellW, hovered);
    }
    this._drawStrip();
    this._updateHex();
  }

  _drawRow(ctx, slot, yTop, bodyX, bodyW, cellW, hovered) {
    const W = this.cssW;
    if (hovered) {
      ctx.fillStyle = 'rgba(120, 170, 240, 0.12)';
      ctx.fillRect(0, yTop, W, ROW_H);
    }
    const cy = yTop + ROW_H * 0.5;
    const proto = this.proto[slot];
    const dir = this.dir[slot];

    // --- left gutter: direction glyph, proto chip, src → dst ---
    // direction glyph
    let glyph = '▼', gcol = 'rgba(90, 220, 150, 0.95)';   // ▼ in (green)
    if (dir === 'out') { glyph = '▲'; gcol = 'rgba(93, 180, 245, 0.95)'; } // ▲ out (blue)
    else if (dir === 'lateral') { glyph = '⇄'; gcol = 'rgba(200, 176, 250, 0.9)'; } // ⇄ lateral
    ctx.font = '10px ui-monospace, Menlo, Consolas, monospace';
    ctx.textBaseline = 'middle';
    ctx.fillStyle = gcol;
    ctx.fillText(glyph, 6, cy);

    // proto chip
    ctx.fillStyle = protoCSS(proto);
    ctx.fillRect(20, cy - 3.5, 7, 7);

    // src → dst (truncated to fit the gutter)
    const label = this.src[slot] + ' → ' + this.dst[slot];
    ctx.fillStyle = 'rgba(176, 199, 224, 0.82)';
    const textMax = bodyX - 34;
    this._fitText(ctx, label, 32, cy, textMax);

    // --- body: byte cells ---
    const n = this.len[slot];
    const ent = this.ent[slot];
    const pr = this.pr[slot] * 255, pg = this.pg[slot] * 255, pb = this.pb[slot] * 255;
    const TINT = 0.42;
    const ITINT = 1 - TINT;
    const entBoost = 0.86 + 0.14 * Math.min(1, ent / ENT_MAX); // high-entropy rows read hotter
    const cellH = ROW_H - 3;
    const yCell = yTop + 1.5;
    const base = slot * MAXB;
    // faint track behind the payload so short rows still read as a lane
    ctx.fillStyle = 'rgba(140, 170, 220, 0.05)';
    ctx.fillRect(bodyX, yCell, bodyW, cellH);
    for (let i = 0; i < n; i++) {
      const v = this.bytes[base + i];
      // darker for low byte values (zeros → near-black); ramp for hue
      const mag = (0.32 + 0.68 * (v / 255)) * entBoost;
      const rr = (RAMP_R[v] * ITINT + pr * TINT) * mag;
      const gg = (RAMP_G[v] * ITINT + pg * TINT) * mag;
      const bb = (RAMP_B[v] * ITINT + pb * TINT) * mag;
      ctx.fillStyle = 'rgb(' + (rr | 0) + ',' + (gg | 0) + ',' + (bb | 0) + ')';
      const x = bodyX + i * cellW;
      ctx.fillRect(x, yCell, cellW > 1.5 ? cellW - 0.5 : cellW, cellH);
    }

    // --- right gutter: entropy meter ---
    const meterX = this.cssW - this.gutterR + 4;
    const meterW = 34;
    const t = Math.max(0, Math.min(1, ent / ENT_MAX));
    // low = cool blue, high = hot magenta
    const er = (70 + t * 180) | 0, eg = (150 - t * 90) | 0, eb = (210 - t * 30) | 0;
    ctx.fillStyle = 'rgba(140, 170, 220, 0.10)';
    ctx.fillRect(meterX, cy - 3, meterW, 6);
    ctx.fillStyle = 'rgb(' + er + ',' + eg + ',' + eb + ')';
    ctx.fillRect(meterX, cy - 3, meterW * t, 6);
    ctx.fillStyle = 'rgba(190, 210, 232, 0.85)';
    ctx.font = '9px ui-monospace, Menlo, Consolas, monospace';
    ctx.fillText(ent.toFixed(2), meterX + meterW + 5, cy);
  }

  // Draw text clipped to a max width, appending an ellipsis if it overflows.
  _fitText(ctx, text, x, y, maxW) {
    if (ctx.measureText(text).width <= maxW) { ctx.fillText(text, x, y); return; }
    let s = text;
    while (s.length > 1 && ctx.measureText(s + '…').width > maxW) s = s.slice(0, -1);
    ctx.fillText(s + '…', x, y);
  }

  // Collapsed "activity strip": the newest row's bytes as one full-width lane.
  _drawStrip() {
    const ctx = this.stripCtx;
    const W = this.el.strip.clientWidth, H = this.el.strip.clientHeight;
    if (W <= 0 || H <= 0) return;
    ctx.clearRect(0, 0, W, H);
    if (this.count === 0) return;
    const slot = (this.count - 1) % CAP;
    const n = this.len[slot];
    const cellW = W / MAXB;
    const pr = this.pr[slot] * 255, pg = this.pg[slot] * 255, pb = this.pb[slot] * 255;
    const ent = this.ent[slot];
    const entBoost = 0.86 + 0.14 * Math.min(1, ent / ENT_MAX);
    const TINT = 0.42, ITINT = 1 - TINT;
    const base = slot * MAXB;
    const cellH = Math.max(4, H - 4);
    const y = (H - cellH) / 2;
    for (let i = 0; i < n; i++) {
      const v = this.bytes[base + i];
      const mag = (0.32 + 0.68 * (v / 255)) * entBoost;
      const rr = (RAMP_R[v] * ITINT + pr * TINT) * mag;
      const gg = (RAMP_G[v] * ITINT + pg * TINT) * mag;
      const bb = (RAMP_B[v] * ITINT + pb * TINT) * mag;
      ctx.fillStyle = 'rgb(' + (rr | 0) + ',' + (gg | 0) + ',' + (bb | 0) + ')';
      ctx.fillRect(i * cellW, y, cellW > 1.5 ? cellW - 0.5 : cellW, cellH);
    }
  }

  // Hex+ASCII inspector line: hovered row if any, else the newest row.
  _updateHex() {
    let abs;
    if (this.hoverActive && this.hoverAbs > 0) abs = this.hoverAbs;
    else abs = this.paused ? this.pauseCount : this.count;
    if (!abs || abs < 1) return;
    const minAbs = Math.max(1, this.count - CAP + 1);
    if (abs < minAbs) return;
    const slot = (abs - 1) % CAP;
    const n = Math.min(this.len[slot], 28);
    const base = slot * MAXB;
    let hex = '', ascii = '';
    for (let i = 0; i < n; i++) {
      const v = this.bytes[base + i];
      hex += (v < 16 ? '0' : '') + v.toString(16) + ' ';
      ascii += printable(v) ? String.fromCharCode(v) : '·';
    }
    if (this.len[slot] > n) hex += '… ';
    const tag = this.proto[slot] + ' ' + this.len[slot] + 'B';
    // escape ascii for HTML
    ascii = ascii.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
    this.el.hex.innerHTML =
      '<span class="sh-sep">' + tag + '</span>&nbsp;&nbsp;' +
      hex.trimEnd() +
      '<span class="sh-sep">&nbsp;&nbsp;|&nbsp;&nbsp;</span>' +
      '<span class="sh-ascii">' + ascii + '</span>';
  }
}
