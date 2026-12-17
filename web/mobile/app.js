// Larik mobile: sessions list, needs-you inbox, machines and one session.
// Data comes from Larik Desktop's phone server (api.js), or from sample data
// (mock.js) when no server answers. The session view is a real terminal:
// wterm on the Ghostty core (term.js).
import { mount, preload } from './term.js';

{
  // Chosen at boot, below.
  let src = window.larikApi;
  let unpaired = false;
  // pairErr is why pairing from a scanned QR code failed, for the pair view.
  let pairErr = '';
  const $ = s => document.querySelector(s);
  const view = $('#view');
  const esc = v => String(v ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

  // Programs as Larik Desktop tiles them (internal/desktop/programs.go).
  const APPS = {
    'claude-code': { name: 'Claude Code', icon: 'brands/claude', tile: 'claude' },
    codex: { name: 'Codex', icon: 'brands/openai', tile: 'codex' },
    '': { name: 'Shell', icon: 'terminal', tile: 'shell' },
  };
  const STATE = { blocked: 'Needs you', working: 'Working', done: 'Done', error: 'Failed', idle: 'Idle' };
  const app = s => APPS[s?.app || ''] || { name: s.app, icon: 'square-terminal', tile: 'shell' };
  // An icon from Larik Desktop's set (icons/), drawn in the text colour.
  const ic = (name, cls = '') => `<i class="i ${cls}" style="--i:url(icons/${name}.svg)" aria-hidden="true"></i>`;
  const machIcon = m => m.glyph || (m.local ? 'laptop' : 'server');

  let filter = localStorage.getItem('larik.machine') || 'all';

  // A session's key: its machine (URL-encoded) and its session id.
  const keyOf = (m, p) => `${encodeURIComponent(m.id)}/${p.sid}`;
  const machOf = key => src.machines().find(x => x.id === decodeURIComponent(key.slice(0, key.lastIndexOf('/'))));
  // Flatten machines → workspaces → panes into rows the views can sort.
  const panes = () => src.machines().flatMap(m => m.workspaces.flatMap(ws =>
    ws.panes.filter(p => p.kind === 'terminal').map(p => ({ ...p, key: keyOf(m, p), mach: m, ws }))));
  const needsYou = () => panes().filter(p => p.status.state === 'blocked').sort((a, b) => b.status.at - a.status.at);

  const since = t => {
    const s = Math.max(0, (Date.now() - t) / 1000 | 0);
    if (s < 60) return 'now';
    if (s < 3600) return `${s / 60 | 0}m`;
    if (s < 86400) return `${s / 3600 | 0}h`;
    return `${s / 86400 | 0}d`;
  };
  const base = d => d.split('/').filter(Boolean).pop() || d;
  // One machine's tile (its Desktop icon with an online dot) and its counts.
  const machTile = m => `<span class="tile mach-tile ${m.online ? '' : 'off'}">${ic(machIcon(m))}<span class="dot"></span></span>`;
  const machSum = m => {
    const ps = m.workspaces.flatMap(ws => ws.panes).filter(p => p.kind === 'terminal');
    return { n: ps.length, needs: ps.filter(p => p.status.state === 'blocked').length,
      sub: m.online ? `${m.host} · ${ps.length} session${ps.length === 1 ? '' : 's'}` : offlineText(m) };
  };
  const offlineText = m => m.lastSeen ? `Offline · last seen ${since(m.lastSeen)} ago` : 'Not connected';
  const pill = st => `<span class="pill ${esc(st)}">${esc(STATE[st] || st)}</span>`;
  const glyph = s => `<span class="tile ${app(s).tile}">${ic(app(s).icon)}</span>`;

  const row = p => `
    <a class="row" href="#/pane/${esc(p.key)}">
      ${glyph(p.status)}
      <span class="main">
        <b>${esc(app(p.status).name)}</b>
        <span class="dir">${esc(p.dir)}</span>
        ${p.status.msg ? `<span class="msg">${esc(p.status.msg)}</span>` : ''}
      </span>
      <span class="side">${pill(p.status.state)}<time>${since(p.status.at)}</time></span>
    </a>`;

  const card = p => `
    <div class="card">
      <a class="row" href="#/pane/${esc(p.key)}">
        ${glyph(p.status)}
        <span class="main"><b>${esc(app(p.status).name)}</b><span class="dir">${esc(p.mach.name)} · ${esc(base(p.dir))}</span></span>
        <span class="side"><time>${since(p.status.at)}</time></span>
      </a>
      <p class="q">${esc(p.status.msg)}</p>
      <div class="acts">
        <button class="btn primary" type="button" data-answer="yes" data-key-of="${esc(p.key)}">Approve</button>
        <button class="btn" type="button" data-answer="no" data-key-of="${esc(p.key)}">Deny</button>
        <a class="btn icon" href="#/pane/${esc(p.key)}" aria-label="Open session">${ICON.open}</a>
      </div>
    </div>`;

  const ICON = {
    back: ic('chevron-down', 'r90'),
    send: ic('chevron-down', 'r180'),
    open: ic('chevron-down', 'r-90'),
  };

  // Empty picture: the Larik app tile over a quiet terminal.
  const EMPTY_ART = `<div class="art" aria-hidden="true"><span class="tile shell big">${ic('square-terminal')}</span><span class="tile larik big">${ic('larik')}</span></div>`;

  // --- Views ---------------------------------------------------------------

  function sessions() {
    const ms = src.machines().filter(m => filter === 'all' || m.id === filter);
    const needs = needsYou().filter(p => filter === 'all' || p.mach.id === filter);
    let h = '<div class="list">';
    if (needs.length) {
      h += `<div class="head needs"><h2>Needs you</h2><small>${needs.length}</small></div>${needs.map(card).join('')}`;
    }
    for (const m of ms) {
      const n = machSum(m).n;
      h += `<div class="head mach-head ${m.online ? '' : 'off'}"><h2>${ic(machIcon(m))}${esc(m.name)}</h2><small>${m.online ? `${n} session${n === 1 ? '' : 's'}` : 'offline'}</small></div>`;
      if (!m.online) {
        h += `<div class="offline-mach">${esc(offlineText(m))}.</div>`;
        continue;
      }
      for (const ws of m.workspaces) {
        const ps = ws.panes.filter(p => p.kind === 'terminal' && p.status.state !== 'blocked')
          .map(p => ({ ...p, key: keyOf(m, p), mach: m, ws }));
        if (!ps.length) continue;
        h += `<div class="ws">${esc(ws.name)}</div>${ps.map(row).join('')}`;
      }
    }
    return h + '</div>';
  }

  function needsView() {
    const needs = needsYou();
    if (!needs.length) {
      return `<div class="empty">${EMPTY_ART}<h2>Nothing needs you</h2><p>When an agent asks a question or waits for approval, it shows up here.</p></div>${notifyHint()}`;
    }
    return `<h1 class="title">Needs you</h1><p class="lede">${needs.length} session${needs.length === 1 ? ' is' : 's are'} waiting on an answer.</p>
      ${notifyHint()}<div class="list" style="padding-top:16px">${needs.map(card).join('')}</div>`;
  }

  function machinesView() {
    const ms = src.machines();
    const items = ms.map(m => {
      const sum = machSum(m);
      const working = m.workspaces.flatMap(ws => ws.panes).filter(p => p.status.state === 'working').length;
      return `<button class="mach" type="button" data-machine="${esc(m.id)}">
        ${machTile(m)}
        <span class="main"><b>${esc(m.name)}</b><small>${esc(sum.sub)}</small></span>
        <span class="counts">${sum.needs ? `<span class="pill blocked">${sum.needs}</span>` : ''}${working ? `<span class="pill working">${working}</span>` : ''}</span>
      </button>`;
    }).join('');
    return `<h1 class="title">Machines</h1><p class="lede">Everything Larik Desktop is connected to.</p>
      <div class="list" style="padding-top:12px">${items}</div>
      ${notifyCard()}
      <div class="pair-card"><b>Pair another phone or tablet</b>
        <p style="margin:0;color:var(--ink-2);font-size:15px">In Larik Desktop, choose <b>Pair a Phone…</b> in the menu bar icon or the command palette (⇧⌘P), and scan its QR code with the other device.</p></div>`;
  }

  // --- Notifications (Web Push) ----------------------------------------------
  // state: hidden (sample data), homescreen (iPhone Safari: install first),
  // unsupported, blocked (denied in Settings), off or on.
  const notify = { state: 'hidden', key: '', finished: false, busy: false };
  const ios = /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);
  const standalone = navigator.standalone === true || matchMedia('(display-mode: standalone)').matches;

  async function refreshNotify() {
    const was = JSON.stringify(notify);
    if (src.mode !== 'live' || !src.push) notify.state = 'hidden';
    else if (!('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) {
      notify.state = ios && !standalone ? 'homescreen' : 'unsupported';
    } else if (Notification.permission === 'denied') notify.state = 'blocked';
    else {
      try {
        const st = await src.push.status();
        notify.key = st.key;
        notify.finished = !!st.finished;
        const reg = await navigator.serviceWorker.getRegistration();
        const sub = await reg?.pushManager.getSubscription();
        notify.state = st.on && sub && Notification.permission === 'granted' ? 'on' : 'off';
        // The browser may have replaced the subscription: tell Desktop.
        if (notify.state === 'on' && sub.endpoint !== st.endpoint) await src.push.save(sub.toJSON(), notify.finished);
      } catch { notify.state = 'off'; }
    }
    if (JSON.stringify(notify) !== was) render(true);
  }

  const b64bytes = s => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), c => c.charCodeAt(0));
  const sameKey = (a, b) => a && new Uint8Array(a).every((x, i) => x === b[i]) && a.byteLength === b.length;

  async function notifyOn() {
    // Ask straight from the tap: iOS only asks from one.
    const perm = await Notification.requestPermission();
    if (perm !== 'granted') { await refreshNotify(); return; }
    render(true); // shows it working: subscribing can take seconds
    const reg = await navigator.serviceWorker.ready;
    const key = b64bytes(notify.key);
    let sub = await reg.pushManager.getSubscription();
    if (sub && !sameKey(sub.options.applicationServerKey, key)) { await sub.unsubscribe(); sub = null; }
    sub ||= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
    await src.push.save(sub.toJSON(), notify.finished);
    toast('Notifications on');
  }

  async function notifyAction(what, checked) {
    if (notify.busy) return;
    notify.busy = what;
    // Not before 'on' asks for permission: that must come straight from the tap.
    if (what !== 'on') render(true);
    try {
      if (what === 'on') await notifyOn();
      else if (what === 'off') {
        await src.push.off();
        const reg = await navigator.serviceWorker.getRegistration();
        await (await reg?.pushManager.getSubscription())?.unsubscribe();
        toast('Notifications off');
      } else if (what === 'test') {
        await src.push.test();
        toast('Sent: it should arrive in a moment');
      } else if (what === 'finished') {
        notify.finished = checked;
        const reg = await navigator.serviceWorker.getRegistration();
        const sub = await reg?.pushManager.getSubscription();
        if (sub) await src.push.save(sub.toJSON(), checked);
      } else if (what === 'hide') {
        localStorage.setItem('larik.notify-hint', '0');
        render(true);
      }
    } catch (x) {
      toast(x.message || 'Something went wrong');
    } finally {
      notify.busy = false;
      render(true);
      refreshNotify();
    }
  }

  function notifyText() {
    switch (notify.state) {
      case 'homescreen': return 'To get notifications on iPhone, add Larik to your Home Screen: tap Share, then <b>Add to Home Screen</b>, and open Larik from there.';
      case 'unsupported': return 'This browser can’t show notifications from Larik.';
      case 'blocked': return 'Notifications are turned off for Larik in this phone’s settings. Turn them on there, then come back.';
      case 'off': return 'Get a notification when an agent needs you, even with Larik closed.';
      case 'on': return 'On: this phone gets a notification when an agent needs you.';
    }
    return '';
  }

  function notifyCard() {
    if (notify.state === 'hidden') return '';
    let h = `<div class="pair-card notify-card"><b>Notifications</b><p>${notifyText()}</p>`;
    const busy = what => notify.busy ? ` disabled${notify.busy === what ? ' aria-busy="true"' : ''}` : '';
    const label = (what, text, doing) => notify.busy === what ? doing : text;
    if (notify.state === 'off') h += `<button class="btn primary" type="button" data-notify="on"${busy('on')}>${label('on', 'Turn On Notifications', 'Turning On…')}</button>`;
    if (notify.state === 'on') {
      h += `<label class="check"><input type="checkbox" data-notify="finished"${notify.finished ? ' checked' : ''}${busy('finished')}> Also when an agent finishes or fails</label>
        <div class="row-btns"><button class="btn" type="button" data-notify="test"${busy('test')}>${label('test', 'Send a Test', 'Sending…')}</button><button class="btn" type="button" data-notify="off"${busy('off')}>${label('off', 'Turn Off', 'Turning Off…')}</button></div>`;
    }
    return h + '</div>';
  }

  // The Needs you tab offers notifications until they are on or dismissed.
  function notifyHint() {
    if (!['off', 'homescreen'].includes(notify.state) || localStorage.getItem('larik.notify-hint') === '0') return '';
    return `<div class="pair-card notify-card hint"><p>${notifyText()}</p><div class="row-btns">
      ${notify.state === 'off' ? `<button class="btn primary" type="button" data-notify="on"${notify.busy ? ' disabled' : ''}>${notify.busy === 'on' ? 'Turning On…' : 'Turn On'}</button>` : ''}
      <button class="btn" type="button" data-notify="hide">Not Now</button></div></div>`;
  }

  function pairView() {
    if (src.mode === 'mock') {
      return `<div class="empty">${EMPTY_ART}<h2>Pair with Larik Desktop</h2><p>This is sample data. Open the address Larik Desktop shows when you choose Pair a Phone.</p></div>
        <div class="pair-card"><a class="btn" href="#/">Back to sessions (sample data)</a></div>`;
    }
    return `<div class="empty">${EMPTY_ART}<h2>Pair with Larik Desktop</h2><p>Scan the QR code Larik Desktop shows with your camera, or enter its code. This phone can then follow your sessions and type into them.</p></div>
      <form class="pair-card" id="pair-form">
        <ol><li>In Larik Desktop, choose <b>Pair a Phone…</b> in the menu bar icon or the command palette (⇧⌘P).</li><li>Scan its QR code, or type the 8-character code under it.</li></ol>
        <label class="field">Code<input id="pair-code" required autocomplete="one-time-code" autocapitalize="characters" autocorrect="off" spellcheck="false" maxlength="9" placeholder="ABCD-EFGH"></label>
        <label class="field">Name for this phone<input id="pair-name" maxlength="64" value="${esc(phoneName())}"></label>
        <p class="err" id="pair-err" role="alert"${pairErr ? '' : ' hidden'}>${esc(pairErr)}</p>
        <button class="btn primary" type="submit" id="pair-go">Pair this phone</button>
      </form>`;
  }
  const phoneName = () => /iPhone/.test(navigator.userAgent) ? 'iPhone' : /iPad/.test(navigator.userAgent) ? 'iPad'
    : /Android/.test(navigator.userAgent) ? 'Android phone' : 'Browser';

  function paneView(key) {
    const p = src.pane(key);
    if (!p) return `<div class="empty"><h2>Session closed</h2><p>This pane is no longer open in Larik Desktop.</p><a class="btn" href="#/">Back to sessions</a></div>`;
    const m = machOf(key);
    const st = p.status;
    return `<section class="session" id="session">
      <header class="s-top">
        <button class="back" type="button" id="back" aria-label="Back">${ICON.back}</button>
        <span class="s-title"><b>${esc(app(st).name)}</b><span>${esc(m.name)} · ${esc(p.dir)}</span></span>
        <span class="s-end">${pill(st.state).replace('class="pill', 'id="s-pill" class="pill')}
          <button class="btn icon ghost" type="button" id="fit" aria-pressed="${fit}" aria-label="${fit ? 'Show actual size' : 'Fit to width'}">${ic(fit ? 'maximize-2' : 'minimize-2')}</button></span>
      </header>
      <div class="s-size" id="s-size">${esc(p.size.cols)} × ${esc(p.size.rows)}, Desktop's size · ${fit ? 'fit to width' : 'scroll sideways'}</div>
      <div id="ask">${askBanner(key, st)}</div>
      <div class="term-wrap" id="term-wrap"><div class="term-stage" id="term-stage"><div class="term" id="term" aria-label="Terminal"></div></div>
        <div class="term-wait" id="term-wait">Starting terminal…</div></div>
      <div class="keys" id="keys">${KEYS.map(([k]) => `<button type="button" data-key="${esc(k)}">${esc(k)}</button>`).join('')}</div>
      <form class="compose" id="compose">
        <input id="msg" autocomplete="off" autocapitalize="off" autocorrect="off" spellcheck="false" enterkeyhint="send" placeholder="Type a line, send with Enter" aria-label="Send a line to the session">
        <button class="btn primary" type="submit" aria-label="Send">${ICON.send}</button>
      </form>
    </section>`;
  }
  const askBanner = (key, st) => st.state !== 'blocked' ? '' : `<div class="ask"><p>${esc(st.msg)}</p><div class="acts">
    <button class="btn primary" type="button" data-answer="yes" data-key-of="${esc(key)}">Approve</button>
    <button class="btn" type="button" data-answer="no" data-key-of="${esc(key)}">Deny</button></div></div>`;

  // Keys a phone keyboard lacks, as the bytes a terminal sends for them.
  const KEYS = [['Esc', '\x1b'], ['Tab', '\t'], ['Ctrl-C', '\x03'], ['↑', '\x1b[A'], ['↓', '\x1b[B'],
    ['←', '\x1b[D'], ['→', '\x1b[C'], ['y', 'y'], ['n', 'n'], ['Enter', '\r']];

  // The terminal of the open session and its stream. Mounting is async
  // (WASM), so a generation number drops a mount that finishes after the
  // user left; output that comes before it is ready waits in a buffer.
  let term = null, termKey = null, termGen = 0, stream = null;
  function closeTerm() {
    termGen++;
    stream?.close();
    term?.destroy();
    term = termKey = stream = null;
  }
  // The pane keeps Desktop's width. "Fit" zooms the grid out to the phone's
  // width; otherwise it shows at actual size and scrolls sideways.
  let fit = localStorage.getItem('larik.fit') === '1';
  function layoutTerm() {
    const wrap = $('#term-wrap'), stage = $('#term-stage');
    if (!wrap || !stage) return;
    stage.style.zoom = 1;
    const z = fit ? Math.min(1, wrap.clientWidth / stage.offsetWidth) : 1;
    stage.style.zoom = z;
    wrap.classList.toggle('fitted', fit);
  }
  addEventListener('resize', layoutTerm);

  // Keep the cursor row in view as output arrives, unless the reader scrolled away.
  let pinned = true;
  function followCursor(force) {
    const wrap = $('#term-wrap'), ta = $('#term textarea');
    if (!wrap || !ta || !(force || pinned)) return;
    requestAnimationFrame(() => {
      const w = wrap.getBoundingClientRect(), c = ta.getBoundingClientRect();
      if (c.bottom > w.bottom || c.top < w.top) wrap.scrollTop += c.bottom - w.bottom + 24;
    });
  }
  document.addEventListener('scroll', e => {
    const wrap = e.target;
    if (wrap.id === 'term-wrap') pinned = wrap.scrollHeight - wrap.scrollTop - wrap.clientHeight < 40;
  }, true);

  async function openTerm(key) {
    const gen = ++termGen;
    const el = $('#term');
    const early = [];
    stream = src.attach(key, d => {
      if (gen !== termGen) return;
      if (term) { term.write(d); followCursor(); } else early.push(d);
    });
    try {
      const { cols, rows } = src.pane(key).size;
      const t = await mount(el, { onData: d => src.input(key, d), cols, rows });
      if (gen !== termGen) { t.destroy(); return; }
      term = t; termKey = key;
      for (const d of early) t.write(d);
      $('#term-wait')?.remove();
      layoutTerm();
      followCursor(true);
    } catch (err) {
      if (gen !== termGen) return;
      const w = $('#term-wait');
      if (w) w.textContent = `The terminal could not start: ${err.message}`;
    }
  }

  // --- Router ----------------------------------------------------------------

  const route = () => {
    const h = location.hash.slice(1) || '/';
    const m = h.match(/^\/pane\/([^/]+\/[\w-]+)$/);
    return m ? { name: 'pane', key: m[1] } : { name: { '/needs': 'needs', '/machines': 'machines', '/pair': 'pair' }[h] || 'sessions' };
  };

  let lastList = '#/', lastHtml = '';
  function updateBadge() {
    const n = needsYou().length;
    $('#badge').hidden = !n;
    $('#badge').textContent = n;
  }

  function render(keepScroll) {
    const r = unpaired ? { name: 'pair' } : route();
    const top = view.scrollTop;
    closeTerm();
    document.body.classList.toggle('unpaired', unpaired);
    document.body.classList.toggle('in-pane', r.name === 'pane');
    const html = r.name === 'pane' ? paneView(r.key)
      : r.name === 'needs' ? needsView()
      : r.name === 'machines' ? machinesView()
      : r.name === 'pair' ? pairView()
      : sessions();
    // An update that changes nothing on screen leaves the page alone, so a
    // tap is never lost to a redraw.
    if (keepScroll && r.name !== 'pane' && html === lastHtml) return;
    lastHtml = html;
    view.innerHTML = html;
    if (keepScroll) view.scrollTop = top;
    for (const a of document.querySelectorAll('.tabs a')) a.classList.toggle('on', a.dataset.tab === r.name);
    updateBadge();
    if (r.name !== 'pane') lastList = location.hash || '#/';
    const mach = src.machines().find(m => m.id === filter);
    $('#machine-name').textContent = mach ? mach.name : 'All machines';
    $('#machine-ic').style.setProperty('--i', `url(icons/${mach ? machIcon(mach) : 'layout-grid'}.svg)`);
    document.title = r.name === 'pane' ? `${app(src.pane(r.key)?.status || {}).name} · Larik` : 'Larik sessions';
    if (r.name === 'pane' && src.pane(r.key)) {
      openTerm(r.key);
      swipeBack($('#session'));
    } else {
      preload();
    }
  }
  addEventListener('hashchange', () => {
    const secret = takeScanned();
    if (secret) start(secret); else render(false);
  });

  // Live updates: re-render in place, keep the reader's scroll position.
  const onEvent = ev => {
    if (ev.type === 'pane.output') return; // terminals have their own streams
    if (ev.type === 'unpaired') { unpaired = true; render(false); return; }
    const r = route();
    if (r.name === 'pane' && ev.key === r.key) {
      // Update the open session in place: re-rendering would drop the terminal.
      if (ev.type === 'pane.closed') render(false);
      else {
        $('#s-pill').outerHTML = pill(ev.status.state).replace('class="pill', 'id="s-pill" class="pill');
        $('#ask').innerHTML = askBanner(r.key, ev.status);
      }
      updateBadge();
      return;
    }
    if (ev.type === 'state' || src.mode === 'mock') {
      if (r.name === 'pane') updateBadge();
      else if (!document.querySelector('#pair-form')) render(true);
    }
    if (ev.type === 'pane.status' && !ev.fresh && ev.status.state === 'blocked' && ev.key !== r.key) {
      toast(`${app(ev.status).name} needs you`);
    }
  };
  setInterval(() => !unpaired && !['pane', 'pair'].includes(route().name) && render(true), 15000);

  // --- Actions -----------------------------------------------------------------

  let toastTimer;
  function toast(t) {
    const el = $('#toast');
    el.textContent = t;
    el.classList.add('show');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.remove('show'), 2200);
  }

  document.addEventListener('click', e => {
    const nb = e.target.closest('button[data-notify]');
    if (nb) { notifyAction(nb.dataset.notify); return; }
    const s = e.target.closest('[data-answer]');
    if (s) {
      // Enter takes the highlighted answer of an agent's prompt (yes); Esc declines.
      const yes = s.dataset.answer === 'yes';
      src.input(s.dataset.keyOf, yes ? '\r' : '\x1b');
      toast(yes ? 'Approved' : 'Denied');
      return;
    }
    const k = e.target.closest('[data-key]');
    if (k) {
      const bytes = KEYS.find(([n]) => n === k.dataset.key)?.[1];
      if (bytes) src.input(route().key, bytes);
      return;
    }
    const mach = e.target.closest('[data-machine]');
    if (mach && !mach.closest('#sheet')) { pick(mach.dataset.machine); location.hash = '#/'; return; }
    if (e.target.closest('#fit')) {
      fit = !fit;
      localStorage.setItem('larik.fit', fit ? '1' : '0');
      const b = $('#fit');
      b.setAttribute('aria-pressed', fit);
      b.setAttribute('aria-label', fit ? 'Show actual size' : 'Fit to width');
      b.innerHTML = ic(fit ? 'maximize-2' : 'minimize-2');
      const p = src.pane(route().key);
      $('#s-size').textContent = `${p.size.cols} × ${p.size.rows}, Desktop's size · ${fit ? 'fit to width' : 'scroll sideways'}`;
      layoutTerm();
      return;
    }
    if (e.target.closest('#back')) { goBack(); }
  });
  document.addEventListener('change', e => {
    if (e.target.matches('input[data-notify="finished"]')) notifyAction('finished', e.target.checked);
  });
  document.addEventListener('submit', async e => {
    if (e.target.id === 'pair-form') {
      e.preventDefault();
      const err = $('#pair-err'), go = $('#pair-go');
      err.hidden = true;
      pairErr = '';
      go.disabled = true;
      try {
        await src.pair($('#pair-code').value, $('#pair-name').value);
        await start();
        toast('Paired');
      } catch (x) {
        err.textContent = x.message;
        err.hidden = false;
      } finally {
        go.disabled = false;
      }
      return;
    }
    if (e.target.id !== 'compose') return;
    e.preventDefault();
    const input = $('#msg');
    const text = input.value.trim();
    if (!text) return;
    src.send(route().key, text);
    input.value = '';
  });

  const goBack = () => { location.hash = lastList; };

  // Machine sheet
  const sheet = $('#sheet');
  function pick(id) {
    filter = id;
    localStorage.setItem('larik.machine', id);
    render(false);
  }
  function openSheet() {
    const ms = src.machines();
    const all = { id: 'all', name: 'All machines', online: true, glyph: 'layout-grid',
      sub: `${ms.filter(m => m.online).length} of ${ms.length} connected`, needs: needsYou().length };
    const opts = [all, ...ms.map(m => ({ ...m, ...machSum(m) }))];
    sheet.innerHTML = `<div class="sheet-in">
      <div class="grab" aria-hidden="true"></div>
      <div class="sheet-head"><h2 id="sheet-title">Show sessions from</h2>
        <button class="btn icon ghost" type="button" id="sheet-close" aria-label="Close">${ic('x')}</button></div>
      <div role="radiogroup" aria-labelledby="sheet-title">${opts.map(o => `
        <button class="opt" type="button" role="radio" aria-checked="${o.id === filter}" data-machine="${esc(o.id)}">
          ${o.id === 'all' ? `<span class="tile mach-tile">${ic('layout-grid')}</span>` : machTile(o)}
          <span class="main"><b>${esc(o.name)}</b><small>${esc(o.sub)}</small></span>
          <span class="end">${o.needs ? `<span class="pill blocked">${o.needs}</span>` : ''}${ic('check', 'tick')}</span>
        </button>`).join('')}</div></div>`;
    sheet.showModal();
    sheet.querySelector('[aria-checked="true"]')?.focus();
  }
  $('#machine-btn').addEventListener('click', openSheet);
  sheet.addEventListener('click', e => {
    const o = e.target.closest('[data-machine]');
    if (o) { pick(o.dataset.machine); sheet.close(); }
    else if (e.target === sheet || e.target.closest('#sheet-close')) sheet.close();
  });

  // Swipe from the left edge to leave a session.
  function swipeBack(el) {
    if (!el) return;
    let x0 = null, dx = 0;
    el.addEventListener('touchstart', e => {
      const t = e.touches[0];
      x0 = t.clientX < 28 ? t.clientX : null;
      dx = 0;
    }, { passive: true });
    el.addEventListener('touchmove', e => {
      if (x0 === null) return;
      dx = Math.max(0, e.touches[0].clientX - x0);
      el.style.transform = `translateX(${dx}px)`;
    }, { passive: true });
    el.addEventListener('touchend', () => {
      if (x0 === null) return;
      el.style.transition = 'transform .18s';
      if (dx > 90) { el.style.transform = 'translateX(100%)'; setTimeout(goBack, 160); }
      else { el.style.transform = ''; setTimeout(() => { el.style.transition = ''; }, 200); }
      x0 = null;
    });
  }

  // Pull to refresh on the lists.
  {
    const ptr = $('#ptr');
    let y0 = null, dy = 0, busy = false;
    view.addEventListener('touchstart', e => {
      y0 = route().name !== 'pane' && view.scrollTop <= 0 && !busy ? e.touches[0].clientY : null;
    }, { passive: true });
    view.addEventListener('touchmove', e => {
      if (y0 === null) return;
      dy = Math.max(0, e.touches[0].clientY - y0);
      ptr.style.transition = 'none';
      ptr.style.height = Math.min(64, dy / 2) + 'px';
    }, { passive: true });
    view.addEventListener('touchend', async () => {
      if (y0 === null) return;
      y0 = null;
      ptr.style.transition = '';
      if (dy / 2 < 48) { ptr.style.height = '0'; return; }
      busy = true;
      ptr.style.height = '48px';
      ptr.classList.add('spin');
      await src.refresh();
      render(true);
      ptr.classList.remove('spin');
      ptr.style.height = '0';
      busy = false;
      toast('Up to date');
    });
  }

  // Offline banner. ?offline forces it so the state can be previewed.
  const net = () => { $('#offline').hidden = navigator.onLine && !location.search.includes('offline'); };
  addEventListener('online', net);
  addEventListener('offline', net);
  net();

  if ('serviceWorker' in navigator && location.protocol !== 'file:') {
    navigator.serviceWorker.register('sw.js').catch(() => {});
    // A tapped notification opens its session here.
    navigator.serviceWorker.addEventListener('message', e => {
      if (e.data?.type === 'open') location.hash = new URL(e.data.url).hash;
    });
  }

  // Boot: the phone server when one answers, else sample data.
  // Desktop's QR code opens #pair=<secret>: take the secret out of the
  // address (and so out of history) at once, and pair with it.
  let off = null;
  // A scan while the app is open only changes the hash: hashchange takes it.
  function takeScanned() {
    if (!location.hash.startsWith('#pair=')) return '';
    const secret = decodeURIComponent(location.hash.slice(6).split('&')[0]);
    history.replaceState(null, '', location.pathname + location.search + '#/');
    return secret;
  }
  async function start(secret = '') {
    let how = await window.larikApi.boot();
    if (secret && how === 'unpaired') {
      try {
        await window.larikApi.pair(secret, phoneName());
        how = await window.larikApi.boot();
        if (how === 'ok') toast('Paired with Larik Desktop');
      } catch (x) {
        pairErr = `This QR code did not pair (${x.message}). In Larik Desktop, choose New Code and scan again, or type the code.`;
      }
    } else if (secret && how === 'ok') {
      toast('This phone is already paired');
    }
    src = how === 'absent' ? window.larikMock : window.larikApi;
    if (how === 'absent') how = await src.boot();
    if (location.search.includes('unpaired')) how = 'unpaired';
    unpaired = how === 'unpaired';
    off?.();
    off = src.subscribe(onEvent);
    if (!unpaired && route().name === 'pair') location.hash = '#/';
    render(false);
    if (!unpaired) refreshNotify();
  }
  // Back from Settings, where notifications may have been allowed.
  document.addEventListener('visibilitychange', () => document.visibilityState === 'visible' && !unpaired && refreshNotify());
  start(takeScanned());
}
