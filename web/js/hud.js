// HTML/CSS overlay: top bar counters, connection state, badges,
// top-talkers panel, protocol legend, and host tooltip.

import { fmtRate, fmtBytes, fmtInt, fmtAgo, protoCSS, PROTO_ORDER } from './util.js';

const CONN_TEXT = {
  connecting: 'connecting…',
  reconnecting: 'reconnecting…',
  connected: 'live capture',
  sim: 'simulated',
};

const MAX_TALKERS = 8;

export class HUD {
  constructor() {
    this.el = {
      iface: document.getElementById('ifaceLabel'),
      demoBadge: document.getElementById('demoBadge'),
      simBadge: document.getElementById('simBadge'),
      cIn: document.getElementById('cIn'),
      cOut: document.getElementById('cOut'),
      cPps: document.getElementById('cPps'),
      cFlows: document.getElementById('cFlows'),
      conn: document.getElementById('conn'),
      connText: document.getElementById('connText'),
      talkerList: document.getElementById('talkerList'),
      legend: document.getElementById('legend'),
      tooltip: document.getElementById('tooltip'),
      inspector: document.getElementById('inspector'),
    };

    // smoothed display values
    this.disp = { in: 0, out: 0, pps: 0, flows: 0 };
    this.target = { in: 0, out: 0, pps: 0, flows: 0 };
    this.textClock = 0;

    // legend
    for (const p of PROTO_ORDER) {
      const item = document.createElement('span');
      item.className = 'lg';
      const dot = document.createElement('span');
      dot.className = 'lg-dot';
      dot.style.background = protoCSS(p);
      dot.style.color = protoCSS(p);
      item.appendChild(dot);
      item.appendChild(document.createTextNode(p));
      this.el.legend.appendChild(item);
    }

    // top-talkers row pool
    this.rows = [];
    for (let i = 0; i < MAX_TALKERS; i++) {
      const li = document.createElement('li');
      const chip = document.createElement('span');
      chip.className = 't-chip';
      const ip = document.createElement('span');
      ip.className = 't-ip';
      const bytes = document.createElement('span');
      bytes.className = 't-bytes';
      li.appendChild(chip); li.appendChild(ip); li.appendChild(bytes);
      li.style.display = 'none';
      this.el.talkerList.appendChild(li);
      this.rows.push({ li, chip, ip, bytes });
    }

    // tooltip internals
    const tt = this.el.tooltip;
    tt.innerHTML =
      '<div class="tt-ip"><span class="tt-chip"></span><span class="tt-addr"></span></div>' +
      '<div class="tt-rdns hidden"></div>' +
      '<div class="tt-geo hidden"></div>' +
      '<div class="tt-row"><span>recent</span><b class="tt-rate"></b></div>' +
      '<div class="tt-row"><span>total</span><b class="tt-total"></b></div>' +
      '<div class="tt-row"><span>proto</span><b class="tt-proto"></b></div>';
    this.tt = {
      chip: tt.querySelector('.tt-chip'),
      addr: tt.querySelector('.tt-addr'),
      rdns: tt.querySelector('.tt-rdns'),
      geo: tt.querySelector('.tt-geo'),
      rate: tt.querySelector('.tt-rate'),
      total: tt.querySelector('.tt-total'),
      proto: tt.querySelector('.tt-proto'),
    };
    this.tipVisible = false;

    this._buildInspector();
    this.onInspectorClose = null;
  }

  // Build the click-to-inspect panel scaffold and wire close controls.
  _buildInspector() {
    const el = this.el.inspector;
    el.innerHTML =
      '<button class="insp-close" aria-label="Close inspector">&times;</button>' +
      '<div class="insp-head">' +
        '<div class="insp-ip"><span class="insp-chip"></span>' +
          '<span class="insp-addr"></span>' +
          '<span class="badge lan insp-lan hidden">lan</span></div>' +
        '<div class="insp-rdns"></div>' +
        '<div class="insp-geo"></div>' +
      '</div>' +
      '<div class="insp-counters">' +
        '<div class="insp-c"><span class="insp-cv insp-in">0 B</span><span class="insp-ck">in</span></div>' +
        '<div class="insp-c"><span class="insp-cv insp-out">0 B</span><span class="insp-ck">out</span></div>' +
      '</div>' +
      '<div class="insp-status hidden"></div>' +
      '<div class="insp-flowwrap"><table class="insp-table">' +
        '<thead><tr><th>port</th><th>proto</th><th class="num">bytes</th>' +
          '<th class="num">pkts</th><th>dir</th><th class="num">seen</th></tr></thead>' +
        '<tbody class="insp-flows"></tbody>' +
      '</table></div>';
    this.insp = {
      chip: el.querySelector('.insp-chip'),
      addr: el.querySelector('.insp-addr'),
      lan: el.querySelector('.insp-lan'),
      rdns: el.querySelector('.insp-rdns'),
      geo: el.querySelector('.insp-geo'),
      cIn: el.querySelector('.insp-in'),
      cOut: el.querySelector('.insp-out'),
      status: el.querySelector('.insp-status'),
      flows: el.querySelector('.insp-flows'),
    };
    el.querySelector('.insp-close').addEventListener('click', () => {
      if (this.onInspectorClose) this.onInspectorClose();
    });
    this.inspVisible = false;
  }

  // Reveal the panel for a host with whatever we already know locally; the
  // live byte counters and flow table are filled by updateInspector().
  showInspector(host) {
    const css = protoCSS(host.proto);
    this.insp.chip.style.background = css;
    this.insp.chip.style.color = css;
    this.insp.addr.textContent = host.ip;
    this._inspMeta(host.rdns, host.city, host.country, host.lan);
    this.insp.status.classList.add('hidden');
    this.insp.cIn.textContent = '—';
    this.insp.cOut.textContent = '—';
    this.el.inspector.classList.remove('hidden');
    document.body.classList.add('inspecting');
    this.inspVisible = true;
  }

  _inspMeta(rdns, city, country, lan) {
    if (rdns) { this.insp.rdns.textContent = rdns; this.insp.rdns.classList.remove('hidden'); }
    else this.insp.rdns.classList.add('hidden');
    const loc = city ? (country ? city + ', ' + country : city) : (country || '');
    if (loc) { this.insp.geo.textContent = loc; this.insp.geo.classList.remove('hidden'); }
    else this.insp.geo.classList.add('hidden');
    this.insp.lan.classList.toggle('hidden', !lan);
  }

  // Fill live counters + flows from a /api/host payload.
  updateInspector(info) {
    if (!info) return;
    this.insp.status.classList.add('hidden');
    this._inspMeta(info.rdns, info.city, info.country, info.lan);
    if (info.flows && info.flows[0]) {
      const css = protoCSS(info.flows[0].proto);
      this.insp.chip.style.background = css;
      this.insp.chip.style.color = css;
    }
    this.insp.cIn.textContent = fmtBytes(info.bytesIn || 0);
    this.insp.cOut.textContent = fmtBytes(info.bytesOut || 0);
    this._flows(info.flows || []);
  }

  _flows(list) {
    const body = this.insp.flows;
    const now = Date.now();
    // reuse existing rows, add/remove as needed (off the hot render loop)
    while (body.children.length < list.length) {
      const tr = document.createElement('tr');
      tr.innerHTML =
        '<td class="f-port"></td>' +
        '<td class="f-proto"><span class="f-chip"></span><span class="f-pname"></span></td>' +
        '<td class="num f-bytes"></td><td class="num f-pkts"></td>' +
        '<td class="f-dir"></td><td class="num f-seen"></td>';
      body.appendChild(tr);
    }
    while (body.children.length > list.length) body.removeChild(body.lastChild);
    for (let i = 0; i < list.length; i++) {
      const f = list[i];
      const tr = body.children[i];
      const css = protoCSS(f.proto);
      tr.querySelector('.f-port').textContent = f.dstPort;
      const chip = tr.querySelector('.f-chip');
      chip.style.background = css; chip.style.color = css;
      tr.querySelector('.f-pname').textContent = f.proto;
      tr.querySelector('.f-bytes').textContent = fmtBytes(f.bytes || 0);
      tr.querySelector('.f-pkts').textContent = fmtInt(f.packets || 0);
      const dirEl = tr.querySelector('.f-dir');
      dirEl.textContent = f.dir === 'in' ? '↓' : '↑';
      dirEl.className = 'f-dir ' + (f.dir === 'in' ? 'dir-in' : 'dir-out');
      tr.querySelector('.f-seen').textContent = f.lastSeenMs ? fmtAgo(now - f.lastSeenMs) : '—';
    }
  }

  inspectorExpired() {
    this.insp.status.textContent = 'host expired';
    this.insp.status.classList.remove('hidden');
  }

  hideInspector() {
    this.inspVisible = false;
    this.el.inspector.classList.add('hidden');
    document.body.classList.remove('inspecting');
  }

  setConn(state) {
    this.el.conn.dataset.state = state;
    this.el.connText.textContent = CONN_TEXT[state] || state;
  }

  setHello(data, simActive) {
    this.el.iface.textContent = data.iface || '—';
    this.el.demoBadge.classList.toggle('hidden', !data.demo);
    this.setSimBadge(simActive);
  }

  setSimBadge(on) {
    this.el.simBadge.classList.toggle('hidden', !on);
  }

  setStats(d) {
    this.target.in = d.bytesInPerSec || 0;
    this.target.out = d.bytesOutPerSec || 0;
    this.target.pps = d.packetsPerSec || 0;
    this.target.flows = d.activeFlows || 0;
    if (d.iface) this.el.iface.textContent = d.iface;
    if (d.demo !== undefined) this.el.demoBadge.classList.toggle('hidden', !d.demo);
    this._talkers(d.topTalkers || []);
  }

  _talkers(list) {
    for (let i = 0; i < MAX_TALKERS; i++) {
      const row = this.rows[i];
      const t = list[i];
      if (!t) { row.li.style.display = 'none'; continue; }
      row.li.style.display = '';
      const css = protoCSS(t.proto);
      row.chip.style.background = css;
      row.chip.style.color = css;
      row.ip.textContent = t.ip;
      row.bytes.textContent = fmtBytes(t.bytes);
    }
  }

  tick(dt) {
    const k = Math.min(1, dt * 5);
    const d = this.disp, t = this.target;
    d.in += (t.in - d.in) * k;
    d.out += (t.out - d.out) * k;
    d.pps += (t.pps - d.pps) * k;
    d.flows += (t.flows - d.flows) * k;
    this.textClock += dt;
    if (this.textClock >= 0.12) {
      this.textClock = 0;
      this.el.cIn.textContent = fmtRate(d.in);
      this.el.cOut.textContent = fmtRate(d.out);
      this.el.cPps.textContent = fmtInt(d.pps);
      this.el.cFlows.textContent = fmtInt(d.flows);
    }
  }

  showTooltip(host, x, y) {
    const tt = this.el.tooltip;
    const css = protoCSS(host.proto);
    this.tt.chip.style.background = css;
    this.tt.chip.style.color = css;
    this.tt.addr.textContent = host.ip;
    if (host.rdns) { this.tt.rdns.textContent = host.rdns; this.tt.rdns.classList.remove('hidden'); }
    else this.tt.rdns.classList.add('hidden');
    const loc = host.city ? (host.country ? host.city + ', ' + host.country : host.city) : (host.country || '');
    if (loc) { this.tt.geo.textContent = loc; this.tt.geo.classList.remove('hidden'); }
    else this.tt.geo.classList.add('hidden');
    this.tt.rate.textContent = fmtRate(host.rate);
    this.tt.total.textContent = fmtBytes(host.bytes);
    this.tt.proto.textContent = host.proto;
    tt.classList.remove('hidden');
    this.tipVisible = true;
    const pad = 16;
    let left = x + pad, top = y + pad;
    const w = tt.offsetWidth, h = tt.offsetHeight;
    if (left + w > window.innerWidth - 8) left = x - w - pad;
    if (top + h > window.innerHeight - 8) top = y - h - pad;
    tt.style.left = left + 'px';
    tt.style.top = top + 'px';
  }

  hideTooltip() {
    if (!this.tipVisible) return;
    this.tipVisible = false;
    this.el.tooltip.classList.add('hidden');
  }
}
