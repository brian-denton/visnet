// WebSocket source with exponential-backoff reconnect.
// After `failThreshold` consecutive failures it reports 'failed' (the app
// switches to the simulator) but keeps probing in the background so a real
// backend can take over the moment it appears.

export class Net {
  constructor({ onMessage, onState }) {
    this.onMessage = onMessage;
    this.onState = onState;
    this.fails = 0;
    this.failThreshold = 3;
    this.ws = null;
    this.timer = 0;
    this.stopped = false;
    this.everConnected = false;
  }

  start() {
    this.stopped = false;
    this._connect();
  }

  stop() {
    this.stopped = true;
    clearTimeout(this.timer);
    if (this.ws) { try { this.ws.close(); } catch (e) { /* noop */ } }
  }

  // On-demand host detail fetch. Resolves the JSON payload; rejects with an
  // Error whose `.status` is set (404 => host expired / unknown).
  async fetchHost(ip) {
    const res = await fetch('/api/host?ip=' + encodeURIComponent(ip));
    if (!res.ok) {
      const err = new Error('host fetch failed: ' + res.status);
      err.status = res.status;
      throw err;
    }
    return res.json();
  }

  _connect() {
    if (this.stopped) return;
    this.onState(this.fails === 0 && !this.everConnected ? 'connecting' : 'reconnecting');
    let ws;
    try {
      ws = new WebSocket(`ws://${location.host}/ws`);
    } catch (e) {
      this._onFail();
      return;
    }
    this.ws = ws;
    ws.onopen = () => {
      this.fails = 0;
      this.everConnected = true;
      this.onState('connected');
    };
    ws.onmessage = (ev) => {
      let msg;
      try { msg = JSON.parse(ev.data); } catch (e) { return; }
      this.onMessage(msg);
    };
    ws.onerror = () => { /* onclose always follows */ };
    ws.onclose = () => {
      if (this.stopped) return;
      this.ws = null;
      this._onFail();
    };
  }

  _onFail() {
    this.fails++;
    if (this.fails >= this.failThreshold) {
      this.onState('failed'); // app may switch to sim; we keep probing slowly
    } else {
      this.onState('reconnecting');
    }
    const delay = Math.min(1000 * Math.pow(2, this.fails - 1), 10000);
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this._connect(), delay);
  }
}
