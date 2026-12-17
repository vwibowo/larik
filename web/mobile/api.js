// The live data source: Larik Desktop's phone server (internal/desktop/phone.go).
// Same methods as the mock (mock.js), so the views don't know which is used.
//
//   GET  /api/state   the machines and their sessions (JSON)
//   GET  /api/events  that state again whenever it changes (server-sent events)
//   GET  /api/term    one session's terminal: snapshot, then output (SSE, base64)
//   POST /api/input   keystrokes for a session
//   POST /api/pair    a pairing code from Desktop's screen → a cookie
//   GET|POST|DELETE /api/push, POST /api/push/test   this phone's notifications
(() => {
  const H = { 'X-Larik': '1' };
  let state = { machines: [] };
  const subs = new Set();
  const emit = ev => subs.forEach(fn => fn(ev));

  // Keys are "<machine id>/<session id>", the machine id URL-encoded.
  const split = key => {
    const i = key.lastIndexOf('/');
    return { m: decodeURIComponent(key.slice(0, i)), s: key.slice(i + 1) };
  };
  const q = key => { const { m, s } = split(key); return `m=${encodeURIComponent(m)}&s=${encodeURIComponent(s)}`; };
  const find = key => {
    const { m, s } = split(key);
    for (const ws of state.machines.find(x => x.id === m)?.workspaces || []) {
      const p = ws.panes.find(p => p.sid === s);
      if (p) return p;
    }
    return null;
  };
  const statuses = st => {
    const out = new Map();
    for (const m of st.machines) for (const ws of m.workspaces) for (const p of ws.panes) {
      out.set(`${encodeURIComponent(m.id)}/${p.sid}`, p.status);
    }
    return out;
  };

  // A new state: say what changed for the views, then that the list did.
  function take(next) {
    const before = statuses(state), after = statuses(next);
    state = next;
    for (const [key, st] of after) {
      const was = before.get(key);
      if (!was || was.state !== st.state || was.msg !== st.msg) emit({ type: 'pane.status', key, status: st, fresh: !was });
    }
    for (const key of before.keys()) if (!after.has(key)) emit({ type: 'pane.closed', key });
    emit({ type: 'state' });
  }

  // stream reads server-sent events with fetch, not EventSource, which some
  // WebKit views never deliver. It reconnects after a drop, calling onOpen
  // each time, until stop(). A 401 (the phone was unpaired) ends it.
  function stream(url, { onOpen, onEvent, onGone }) {
    const ctl = new AbortController();
    let stopped = false;
    (async () => {
      for (let wait = 500; !stopped; wait = Math.min(wait * 2, 10000)) {
        try {
          const r = await fetch(url, { signal: ctl.signal, cache: 'no-store' });
          if (r.status === 401) { onGone?.(); return; }
          if (!r.ok) throw new Error(r.status);
          wait = 500;
          onOpen?.();
          const reader = r.body.pipeThrough(new TextDecoderStream()).getReader();
          let buf = '', type = 'message', data = [];
          for (;;) {
            const { value, done } = await reader.read();
            if (done) break;
            buf += value;
            let nl;
            while ((nl = buf.indexOf('\n')) >= 0) {
              const line = buf.slice(0, nl).replace(/\r$/, '');
              buf = buf.slice(nl + 1);
              if (line === '') {
                if (data.length) onEvent(type, data.join('\n'));
                if (type === 'end') { stopped = true; return; }
                type = 'message'; data = [];
              } else if (line.startsWith('event:')) type = line.slice(6).trim();
              else if (line.startsWith('data:')) data.push(line.slice(5).replace(/^ /, ''));
            }
          }
        } catch (e) {
          if (stopped || e.name === 'AbortError') return;
        }
        await new Promise(r => setTimeout(r, wait));
      }
    })();
    return { close() { stopped = true; ctl.abort(); } };
  }

  let events = null;
  function follow() {
    events?.close();
    events = stream('api/events', {
      onEvent: (type, data) => { if (type === 'state') take(JSON.parse(data)); },
      onGone: () => emit({ type: 'unpaired' }),
    });
  }

  const b64 = s => Uint8Array.from(atob(s), c => c.charCodeAt(0));

  window.larikApi = {
    mode: 'live',
    // boot reads the state: 'ok', 'unpaired', or 'absent' when no phone
    // server answers (a plain static server, for working on the UI).
    async boot() {
      let r;
      try { r = await fetch('api/state', { cache: 'no-store' }); } catch { return 'absent'; }
      if (r.status === 401) return 'unpaired';
      if (!r.ok || !(r.headers.get('content-type') || '').includes('json')) return 'absent';
      state = await r.json();
      follow();
      return 'ok';
    },
    async pair(code, name) {
      const r = await fetch('api/pair', { method: 'POST', headers: { ...H, 'Content-Type': 'application/json' },
        body: JSON.stringify({ code, name }) });
      if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || 'Pairing failed');
    },
    machines: () => state.machines,
    pane: find,
    // attach streams a session's terminal into onData until close(). After a
    // reconnect the snapshot comes again, so the terminal is reset first.
    attach(key, onData) {
      // One decoder per connection: a character split across two chunks joins up.
      let opened = false, utf8 = new TextDecoder();
      return stream(`api/term?${q(key)}`, {
        onOpen: () => { utf8 = new TextDecoder(); if (opened) onData('\x1bc'); opened = true; },
        onEvent: (type, data) => { if (type === 'message') onData(utf8.decode(b64(data), { stream: true })); },
        onGone: () => emit({ type: 'unpaired' }),
      });
    },
    input(key, data) {
      return fetch(`api/input?${q(key)}`, { method: 'POST', headers: { ...H, 'Content-Type': 'application/octet-stream' },
        body: new TextEncoder().encode(data) }).catch(() => {});
    },
    send(key, text) { return this.input(key, text + '\r'); },
    async refresh() {
      const r = await fetch('api/state', { cache: 'no-store' });
      if (r.ok) take(await r.json());
    },
    subscribe(fn) { subs.add(fn); return () => subs.delete(fn); },
    // push turns this phone's notifications on and off (Web Push).
    push: {
      async status() {
        const r = await fetch('api/push', { cache: 'no-store' });
        if (!r.ok) throw new Error('Could not read notification settings');
        return r.json();
      },
      save: (sub, finished) => call('POST', 'api/push', { ...sub, finished }),
      off: () => call('DELETE', 'api/push'),
      test: () => call('POST', 'api/push/test'),
    },
  };

  async function call(method, url, body) {
    const r = await fetch(url, { method, headers: { ...H, 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body) });
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || `Request failed (${r.status})`);
  }
})();
