// Mock data source for the Larik mobile UI, used when no phone server answers
// (a plain static server while working on the UI).
//
// Shapes follow `larik desktop control workspace list` and `events`, with the
// machines Desktop is connected to on top. A pane is addressed by
// "<machine>/<pane id>" because pane ids are only unique per machine.
//
// Pane output is a byte stream with ANSI escapes, as a PTY gives it: read(key)
// is the replay so far, and pane.output events carry each new chunk. input()
// takes raw keystrokes from the terminal; the mock echoes them like a shell.
//
// A real source (the streaming server, later) replaces this object with the
// same methods: machines(), pane(key), read(key), input(key, data), send(key,
// line), subscribe(fn), refresh().
(() => {
  const t0 = Date.now();
  const ago = s => t0 - s * 1000;

  const machines = [
    { id: 'local', name: 'This Mac', host: 'MacBook Pro', glyph: 'laptop', local: true, online: true, workspaces: [
      { id: 1, name: 'larik-hardness', active: true, panes: [
        { id: 50, kind: 'terminal', dir: '~/Code/larik-hardness', sid: '6835449dc854',
          status: { app: 'claude-code', state: 'blocked', msg: 'Allow edit to internal/desktop/control_wait.go?', at: ago(40) } },
        { id: 72, kind: 'terminal', dir: '~/Code/larik-hardness', sid: 'c0c334c936b5',
          status: { app: '', state: 'working', msg: 'go test ./internal/desktop/...', at: ago(95) } },
        { id: 2, kind: 'terminal', dir: '~/Code/larik-hardness', sid: '7a1baf19fc6a',
          status: { app: 'codex', state: 'idle', msg: 'Waiting for a prompt', at: ago(1260) } },
      ] },
      { id: 3, name: 'website', panes: [
        { id: 81, kind: 'terminal', dir: '~/Code/larik-hardness/website', sid: '1f02aa7c9e10',
          status: { app: '', state: 'done', msg: 'npm run build finished', at: ago(640) } },
      ] },
    ] },
    { id: 'devbox', name: 'devbox', host: 'ssh devbox', glyph: 'server', online: true, workspaces: [
      { id: 1, name: 'api', active: true, panes: [
        { id: 4, kind: 'terminal', dir: '~/src/api', sid: '9b3e01d4c2aa',
          status: { app: 'claude-code', state: 'working', msg: 'Checking the migration plan', at: ago(12) } },
        { id: 7, kind: 'terminal', dir: '~/src/api', sid: '44c0e2f9ab31',
          status: { app: '', state: 'error', msg: 'make deploy-staging exited 2', at: ago(1850) } },
      ] },
    ] },
    { id: 'gpu', name: 'gpu-runner', host: 'ssh gpu-runner', glyph: 'server', online: false, lastSeen: ago(7400), workspaces: [] },
  ];

  // Each pane keeps the size it has in Desktop; the phone never resizes it.
  for (const m of machines) for (const ws of m.workspaces) for (const p of ws.panes) {
    p.size = p.status.app ? { cols: 104, rows: 34 } : { cols: 132, rows: 30 };
  }

  const L = (t, c = '') => ({ t, c });
  const output = {
    'local/6835449dc854': [
      L('╭ Claude Code', 'dim'),
      L('> make wait return when the pane closes, not only on timeout', 'dim'),
      L(''),
      L('● Read internal/desktop/control_wait.go (212 lines)'),
      L('● Read internal/desktop/events.go (188 lines)'),
      L('● The wait loop only checks the status book; a closed pane never'),
      L('  reaches it, so wait sleeps until --timeout. I\'ll watch pane.closed'),
      L('  as well and return matched "exit".'),
      L(''),
      L('● Update internal/desktop/control_wait.go', 'accent'),
      L('  141   case ev := <-sub:', 'dim'),
      L('  142 -   if ev.Kind != "pane.status" {', 'err'),
      L('  142 +   if ev.Kind == "pane.closed" && ev.Pane == id {', 'ok'),
      L('  143 +     return waitResult{Matched: "exit"}, nil', 'ok'),
      L('  144 +   }', 'ok'),
      L('  145 +   if ev.Kind != "pane.status" {', 'ok'),
      L('  146       continue', 'dim'),
      L(''),
      L('Do you want to make this edit to control_wait.go?', 'accent'),
      L('  1. Yes'),
      L('  2. Yes, and don\'t ask again this session'),
      L('  3. No, and tell Claude what to do differently'),
    ],
    'local/c0c334c936b5': [
      L('~/Code/larik-hardness $ go test ./internal/desktop/...', 'dim'),
      L('ok   larik/internal/desktop/pane      0.412s'),
      L('ok   larik/internal/desktop/plugins   1.087s'),
      L('ok   larik/internal/desktop/rex       2.930s'),
      L('     running larik/internal/desktop …', 'dim'),
    ],
    'local/7a1baf19fc6a': [
      L('codex', 'dim'),
      L('Reviewed 8850b0f: sidebar lists every connected machine.'),
      L('No issues found in attention.go or inbox.go.'),
      L(''),
      L('›', 'dim'),
    ],
    'local/1f02aa7c9e10': [
      L('~/Code/larik-hardness/website $ npm run build', 'dim'),
      L('> larik-website@0.1.0 build'),
      L('> go run .'),
      L('built 42 pages in 1.8s', 'ok'),
      L('~/Code/larik-hardness/website $', 'dim'),
    ],
    'devbox/9b3e01d4c2aa': [
      L('╭ Claude Code', 'dim'),
      L('> check the 0042 migration is safe to run on staging', 'dim'),
      L(''),
      L('● Read migrations/0042_add_index_orders.sql'),
      L('● The index is created without CONCURRENTLY, so it locks writes'),
      L('  on orders for the length of the build.'),
      L('● Bash(psql $STAGING -c "select count(*) from orders")', 'accent'),
      L('  ⎿ 18 204 551', 'dim'),
    ],
    'devbox/44c0e2f9ab31': [
      L('~/src/api $ make deploy-staging', 'dim'),
      L('building image api:3f9c2e1 …'),
      L('pushing to registry … done'),
      L('Error: rollout status: deployment "api" exceeded its progress deadline', 'err'),
      L('make: *** [deploy-staging] Error 2', 'err'),
      L('~/src/api $', 'dim'),
    ],
  };

  // A loop of status changes so the list moves while you look at it.
  const script = [
    ['devbox/9b3e01d4c2aa', { app: 'claude-code', state: 'blocked', msg: 'Run psql against staging to add the index?' },
      [L(''), L('Claude wants to run: psql $STAGING -f migrations/0042_fixed.sql', 'accent'), L('  1. Yes'), L('  2. No')]],
    ['local/c0c334c936b5', { app: '', state: 'done', msg: 'go test passed' },
      [L('ok   larik/internal/desktop       6.204s', 'ok'), L('~/Code/larik-hardness $', 'dim')]],
    ['local/7a1baf19fc6a', { app: 'codex', state: 'working', msg: 'Reviewing control_wait.go' },
      [L('› review the uncommitted change'), L('Reading internal/desktop/control_wait.go …', 'dim')]],
    ['local/7a1baf19fc6a', { app: 'codex', state: 'idle', msg: 'Review done, 1 suggestion' },
      [L('Suggest a test for wait on a pane that closes mid-wait.'), L('›', 'dim')]],
    ['local/c0c334c936b5', { app: '', state: 'working', msg: 'go vet ./...' },
      [L('~/Code/larik-hardness $ go vet ./...', 'dim')]],
  ];

  // Lines become what a PTY would print: SGR colours and CRLF line ends.
  const SGR = { dim: '2', ok: '32', err: '31', accent: '95', you: '1' };
  const ansi = lines => lines.map(l => (SGR[l.c] ? `\x1b[${SGR[l.c]}m${l.t}\x1b[0m` : l.t) + '\r\n').join('');
  const stream = {};
  for (const k in output) stream[k] = ansi(output[k]);

  const subs = new Set();
  const emit = ev => subs.forEach(fn => fn(ev));
  const find = key => {
    const i = key.lastIndexOf('/');
    const mach = machines.find(x => x.id === decodeURIComponent(key.slice(0, i)));
    for (const ws of mach?.workspaces || []) {
      const p = ws.panes.find(p => p.sid === key.slice(i + 1));
      if (p) return p;
    }
    return null;
  };
  const print = (key, data) => {
    stream[key] = (stream[key] || '') + data;
    emit({ type: 'pane.output', key, data });
  };
  const setStatus = (key, st, lines = []) => {
    const p = find(key);
    if (!p) return;
    p.status = { ...st, at: Date.now() };
    emit({ type: 'pane.status', key, status: p.status });
    if (lines.length) print(key, ansi(lines));
  };

  // A typed line: approve or decline a blocked pane, otherwise just a new prompt.
  // In a prompt, Enter takes the highlighted answer (yes) and Esc declines,
  // as Claude Code and Codex do; 1/y and 2/n also answer.
  const line = (key, text) => {
    const p = find(key);
    if (!p || p.status.state !== 'blocked') return;
    const t = text.trim();
    const yes = t === '' || /^(1|y|yes)$/i.test(t);
    if (!yes && !/^(2|3|n|no|esc)$/i.test(t)) return;
    setTimeout(() => setStatus(key, {
      app: p.status.app, state: 'working', msg: yes ? 'Continuing' : 'Taking another approach',
    }, [L(yes ? '● Approved from phone' : '● Declined from phone', yes ? 'ok' : 'err')]), 400);
  };

  const typed = {};
  const input = (key, data) => {
    for (let i = 0; i < data.length; i++) {
      const c = data[i];
      if (c === '\x1b') { // an escape sequence (arrows) is skipped; Esc alone declines
        if (data[i + 1] === '[') { i += 2; while (i < data.length && !/[@-~]/.test(data[i])) i++; }
        else line(key, 'esc');
        continue;
      }
      if (c === '\r') { print(key, '\r\n'); line(key, typed[key] || ''); typed[key] = ''; }
      else if (c === '\x7f') { if (typed[key]) { typed[key] = typed[key].slice(0, -1); print(key, '\b \b'); } }
      else if (c === '\x03') { print(key, '^C\r\n'); typed[key] = ''; }
      else if (c === '\t') print(key, '  ');
      else if (c >= ' ') { typed[key] = (typed[key] || '') + c; print(key, c); }
    }
  };

  let step = 0;
  setInterval(() => {
    const [key, st, lines] = script[step++ % script.length];
    if (find(key)?.status.state === 'blocked') return; // leave a question for the user
    setStatus(key, st, lines);
  }, 7000);

  window.larikMock = {
    mode: 'mock',
    boot: async () => 'ok',
    machines: () => machines,
    pane: find,
    attach(key, onData) {
      onData(stream[key] || '');
      const off = window.larikMock.subscribe(ev => { if (ev.type === 'pane.output' && ev.key === key) onData(ev.data); });
      return { close: off };
    },
    input,
    send: (key, text) => input(key, text + '\r'),
    refresh: () => new Promise(r => setTimeout(r, 600)),
    subscribe(fn) { subs.add(fn); return () => subs.delete(fn); },
  };
})();
