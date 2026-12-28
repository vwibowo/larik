// Larik trace inspector. Reads /api (served by `larik trace`) and renders a session's trace.jsonl as a
// dev-tools style waterfall: task → step → model calls, tool calls, events. Everything from the trace is put in
// the page as text (textContent), never as HTML.
"use strict";

const $ = (id) => document.getElementById(id);
const state = {
  sessions: [], sid: "", events: [], offset: 0, loading: false,
  tasks: [], rows: [], open: new Set(), sel: null, tab: "details",
  filters: { model: true, tool: true, event: true, phase: false, errors: false }, query: "", timer: 0,
  es: null, view: "waterfall", pending: 0, wdir: "",
};

// ---------- helpers ----------

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined && text !== null) e.textContent = String(text);
  return e;
}
function time(s) { // Go writes nanoseconds; keep milliseconds for Date
  return Date.parse(String(s).replace(/(\.\d{3})\d+/, "$1"));
}
function dur(ms) {
  if (ms === undefined || ms === null || isNaN(ms)) return "";
  if (ms < 1) return "<1 ms";
  if (ms < 1000) return Math.round(ms) + " ms";
  if (ms < 60000) return (ms / 1000).toFixed(ms < 10000 ? 2 : 1) + " s";
  const m = Math.floor(ms / 60000), s = Math.round((ms % 60000) / 1000);
  return m + "m " + String(s).padStart(2, "0") + "s";
}
function num(n) { return n === undefined || n === null ? "" : Number(n).toLocaleString(); }
function bytes(n) {
  if (!n) return "0 B";
  if (n < 1024) return n + " B";
  if (n < 1 << 20) return (n / 1024).toFixed(1) + " KB";
  return (n / (1 << 20)).toFixed(1) + " MB";
}
// A meta-level trace replaces content with its size: {"chars": n} or {"bytes": n}.
function isMeta(v) { return v && typeof v === "object" && !Array.isArray(v) && ("chars" in v || "bytes" in v) && Object.keys(v).length === 1; }
function text(v) {
  if (v === undefined || v === null) return "";
  if (isMeta(v)) return "";
  return typeof v === "string" ? v : JSON.stringify(v, null, 2);
}
function metaNote(v) { return isMeta(v) ? `not recorded (metadata trace): ${num(v.chars ?? v.bytes)} ${"chars" in v ? "characters" : "bytes"}` : ""; }
function oneLine(s, n = 140) { s = String(s || "").replace(/\s+/g, " ").trim(); return s.length > n ? s.slice(0, n - 1) + "…" : s; }
function failedOutcome(o) { return o && o !== "ok"; }

async function api(path) {
  const r = await fetch(path, { credentials: "same-origin", cache: "no-store" });
  if (!r.ok) throw new Error((await r.text()) || r.statusText);
  return r.json();
}

// ---------- sessions ----------

async function loadSessions() {
  try { state.sessions = await api("/api/sessions"); } catch (e) { showEmpty(String(e.message || e)); return; }
  renderSessions();
  const [, want, ev, sum] = location.hash.match(/^#\/s\/([^/]+)(?:\/e\/(.+)|\/(summary))?$/) || [];
  if (ev) state.want = decodeURIComponent(ev);
  if (sum) setView("summary");
  const first = state.sessions.find((s) => s.trace_bytes > 0);
  // #/w/<folder> (Larik Desktop's Trace pane): the newest traced session of that folder, or of the nearest folder
  // above it, since the terminal may have moved into a subfolder.
  const [, wdir] = location.hash.match(/^#\/w\/(.+)$/) || [];
  if (wdir) {
    state.wdir = decodeURIComponent(wdir).replace(/(.)\/+$/, "$1");
    if (!pickFolder()) {
      $("crumb").textContent = state.wdir;
      showEmpty("No session started in " + state.wdir + " has a trace yet.", true);
    }
    return;
  }
  const pick = want && state.sessions.some((s) => s.id === want) ? want : first ? first.id : "";
  if (pick) selectSession(pick); else showEmpty("No session has a trace yet.");
}

// pickFolder opens the newest traced session started in state.wdir or the nearest folder above it.
function pickFolder() {
  const dir = state.wdir;
  const under = (w) => w && (dir === w || dir.startsWith(w.endsWith("/") ? w : w + "/"));
  const best = state.sessions.filter((s) => s.trace_bytes > 0 && under(s.workdir))
    .sort((a, b) => b.workdir.length - a.workdir.length)[0]; // nearest folder; the list is newest first and the sort is stable
  if (!best) return false;
  state.wdir = "";
  selectSession(best.id);
  return true;
}

function renderSessions() {
  const list = $("sessionList"), q = $("sessionFilter").value.toLowerCase();
  list.replaceChildren();
  for (const s of state.sessions) {
    const hay = (s.title + " " + s.workdir + " " + s.model + " " + s.id).toLowerCase();
    if (q && !hay.includes(q)) continue;
    const li = el("li", (s.id === state.sid ? "sel " : "") + (s.trace_bytes ? "" : "untraced"));
    li.append(el("div", "t", s.title || s.id));
    const when = s.updated ? new Date(time(s.updated)).toLocaleString() : "";
    li.append(el("div", "m", [s.provider && s.model ? s.provider + "/" + s.model : "", when].filter(Boolean).join(" · ")));
    li.append(el("div", "m", s.trace_bytes ? "trace " + bytes(s.trace_bytes) : "no trace"));
    li.title = s.workdir;
    li.addEventListener("click", () => selectSession(s.id));
    list.append(li);
  }
}

async function selectSession(id) {
  clearTimeout(state.timer); stopLive();
  state.sid = id; state.events = []; state.offset = 0; state.sel = null; state.open = new Set();
  if (!location.hash.startsWith("#/s/" + id)) history.replaceState(null, "", "#/s/" + id);
  renderSessions();
  const s = state.sessions.find((x) => x.id === id);
  $("crumb").textContent = s ? (s.title || s.id) + " — " + s.workdir : id;
  $("details").replaceChildren(el("div", "placeholder", "Select a row to see what was sent, what came back, and how long it took."));
  if (s && s.rotated) await readAll("rotated", 0, true);
  await poll(true);
  startLive();
}

// Live: the server pushes each new slice of trace.jsonl (Server-Sent Events). On an error the stream is reopened
// from where it got to, not from where it started, so nothing is read twice.
function stopLive() { if (state.es) { state.es.close(); state.es = null; } clearTimeout(state.timer); }
function startLive() {
  stopLive();
  if (!$("live").checked || !state.sid || typeof EventSource === "undefined") return;
  const sid = state.sid;
  const es = new EventSource(`/api/sessions/${encodeURIComponent(sid)}/stream?offset=${state.offset}`);
  state.es = es;
  es.onmessage = (m) => {
    if (sid !== state.sid) return;
    let p; try { p = JSON.parse(m.data); } catch (_) { return; }
    if (p.reset) state.events = [];
    for (const e of p.events) state.events.push(e);
    state.offset = p.next;
    // A timer, not requestAnimationFrame: a background tab would hold frames back and the view would fall behind.
    if (!state.pending) state.pending = setTimeout(() => { state.pending = 0; build(false); }, 60);
  };
  es.onerror = () => {
    es.close();
    if (state.es === es) { state.es = null; state.timer = setTimeout(startLive, 2000); }
  };
}

async function readAll(part, offset, older) {
  for (let guard = 0; guard < 1000; guard++) {
    const p = await api(`/api/sessions/${encodeURIComponent(state.sid)}/events?offset=${offset}` + (part ? "&part=" + part : ""));
    if (p.reset && !older) { state.events = []; }
    for (const raw of p.events) state.events.push(raw);
    if (p.next === offset || p.next >= p.size) return p.next;
    offset = p.next;
  }
  return offset;
}

async function poll(first) {
  if (state.loading) return;
  state.loading = true;
  const sid = state.sid;
  try {
    const before = state.events.length;
    const p = await api(`/api/sessions/${encodeURIComponent(sid)}/events?offset=${state.offset}`);
    if (sid !== state.sid) return;
    if (p.reset) { state.events = []; }
    state.events.push(...p.events);
    state.offset = p.next;
    if (p.next < p.size) state.offset = await readAll("", p.next);
    if (first || state.events.length !== before || p.reset) build(first);
  } catch (e) {
    if (first) showEmpty(String(e.message || e));
  } finally {
    state.loading = false;
  }
}

function showEmpty(msg, hint) {
  $("waterfall").replaceChildren(); $("summary").replaceChildren(); $("axis").replaceChildren();
  const e = $("empty"); e.hidden = false; e.replaceChildren(el("div", "", msg));
  if (hint) { const p = el("p"); p.append("Run larik with "); p.append(el("code", "", "--trace")); p.append(" or set "); p.append(el("code", "", '"debug_trace": {"level": "full"}')); p.append(" in config.json."); e.append(p); }
}

// ---------- model: events → tasks → rows ----------

function build(first) {
  const tasks = new Map(), spans = new Map(), delegated = new Map(), workers = new Map();
  const task = (id, t) => {
    if (!tasks.has(id)) tasks.set(id, { id, kind: "task", t0: t, t1: t, children: [], steps: new Map(), evs: [], data: {} });
    return tasks.get(id);
  };
  const stepOf = (tk, n, t) => {
    if (!n) return tk;
    if (!tk.steps.has(n)) {
      const s = { id: tk.id + "/s" + n, kind: "step", step: n, t0: t, t1: t, children: [], evs: [], data: {} };
      tk.steps.set(n, s); tk.children.push(s);
    }
    return tk.steps.get(n);
  };
  for (const e of state.events) {
    const t = time(e.t), tk = task(e.task, t);
    tk.t1 = Math.max(tk.t1, t + (e.type === "phase" ? e.dur_ms || 0 : 0));
    if (e.type === "task_start") { tk.t0 = t; tk.start = e; tk.data = e.data || {}; tk.evs.push(e); continue; }
    if (e.type === "task_end") { tk.end = e; tk.t1 = t; tk.outcome = e.outcome; tk.evs.push(e); continue; }
    // Nested work hangs under what started it: a worker under its subagents call, a worker's calls and timings under
    // the worker, an `mcp call` under the bash command that ran it.
    const parent = (e.parent && spans.get(e.parent)) || (e.worker && workers.get(e.task + "/" + e.worker)) || stepOf(tk, e.step, t);
    if (e.type.endsWith("_start")) {
      const kind = e.type.slice(0, -6);
      const n = { id: e.span, kind, step: e.step, call: e.call, t0: t, t1: null, start: e, evs: [e], data: e.data || {}, children: [] };
      spans.set(e.span, n); parent.children.push(n);
      if (kind === "worker" && e.worker) workers.set(e.task + "/" + e.worker, n);
      continue;
    }
    if (e.type.endsWith("_end") && spans.has(e.span)) {
      const n = spans.get(e.span);
      n.end = e; n.t1 = t; n.outcome = e.outcome; n.evs.push(e);
      continue;
    }
    if ((e.type === "attempt_error" && spans.has(e.span)) || e.type === "retry") {
      let n = spans.get(e.span);
      if (!n) n = [...spans.values()].reverse().find((x) => x.kind === "model" && x.start.task === e.task && x.call === e.call);
      if (n) {
        n.evs.push(e);
        n.children.push({ id: "a" + n.evs.length + n.id, kind: e.type === "retry" ? "event" : "error", label: e.type === "retry" ? "retry" : "error",
          t0: t, t1: t + (e.data && e.data.wait_ms ? e.data.wait_ms : 0), evs: [e], data: e.data || {}, children: [], point: e.type !== "retry",
          outcome: e.type === "retry" ? "ok" : "error" });
        continue;
      }
    }
    if (e.type === "delegated_tool" && e.data && e.data.id) { // one tool's running → completed events become one row
      let n = delegated.get(e.task + e.data.id);
      if (!n) {
        n = { id: "dt" + e.data.id + e.task, kind: "tool", delegated: true, t0: t, t1: null, evs: [], data: {}, children: [] };
        delegated.set(e.task + e.data.id, n); parent.children.push(n);
      }
      n.evs.push(e); Object.assign(n.data, Object.fromEntries(Object.entries(e.data).filter(([, v]) => v !== "" && v !== null)));
      if (e.data.state && e.data.state !== "running") { n.t1 = t; n.outcome = /fail|error/.test(e.data.state) ? "error" : "ok"; }
      continue;
    }
    const kind = e.type === "phase" ? "phase" : "event";
    parent.children.push({ id: "p" + spans.size + "-" + parent.children.length + e.type + t, kind, label: e.type, t0: t,
      t1: kind === "phase" ? t + (e.dur_ms || 0) : t, point: kind !== "phase", evs: [e], data: e.data || {}, children: [], outcome: e.outcome });
  }
  for (const n of spans.values()) if (n.kind === "model" && n.outcome === "ok") for (const c of n.children) if (c.kind === "error") c.recovered = true;
  // A span still open when its task ended never finished (an `mcp call` killed by the command's timeout, a crash):
  // it ends with the task, marked, instead of growing as "running" forever.
  for (const n of [...spans.values(), ...delegated.values()]) {
    const tk = n.t1 == null && tasks.get(n.evs[0].task);
    if (tk && tk.end) { n.t1 = Math.max(n.t0, tk.t1); n.outcome = "unfinished"; n.unfinished = true; }
  }
  const now = Date.now();
  for (const tk of tasks.values()) {
    for (const s of tk.steps.values()) {
      for (const c of s.children) { s.t0 = Math.min(s.t0, c.t0); s.t1 = Math.max(s.t1, c.t1 ?? c.t0); }
      s.outcome = "";
    }
    if (!tk.end) tk.running = true;
    tk.t1 = tk.end ? tk.t1 : Math.max(tk.t1, now);
  }
  state.tasks = [...tasks.values()].sort((a, b) => a.t0 - b.t0);
  if (!state.tasks.length) { showEmpty("This session has no trace yet.", true); return; }
  $("empty").hidden = true;
  if (first || !state.open.size) { // open the newest task and its steps
    const last = state.tasks[state.tasks.length - 1];
    state.open.add(last.id); for (const s of last.steps.values()) state.open.add(s.id);
  }
  render();
  if (state.want) { // a link to one event: open what contains it and select it
    const path = pathTo(state.want);
    if (path) { for (const p of path.slice(0, -1)) state.open.add(p.id); state.want = ""; render(); select(path[path.length - 1].id); }
  }
}

function kindOf(n) { return n.kind === "error" ? "error" : n.kind; }
function visible(n) {
  const f = state.filters;
  if (n.kind === "model" && !f.model) return false;
  if ((n.kind === "tool" || n.kind === "mcp") && !f.tool) return false;
  if ((n.kind === "event" || n.kind === "error") && !f.event) return false;
  if (n.kind === "phase" && !f.phase) return false;
  return true;
}
// A failure is the row's own outcome; a task or step fails when something in it did. A model call that failed an
// attempt and then succeeded is a warning (it recovered), not a failure. Timing spans never count.
function failed(n) {
  if (n.kind === "phase" || n.kind === "step") return false;
  return n.kind === "error" ? !n.recovered : failedOutcome(n.outcome);
}
// Amber: a model call that recovered from a failed attempt, or a task or step with a failure inside.
function warned(n) { return !failed(n) && n.children.some((c) => c.kind === "error" || failed(c) || warned(c)); }
function hasProblem(n) { return failed(n) || warned(n); }
function problems(root) {
  const out = [];
  const walk = (n) => { if (n.kind !== "task" && n.kind !== "step" && n.kind !== "phase" && (failed(n) || (warned(n) && n.kind === "model"))) out.push(n); n.children.forEach(walk); };
  walk(root);
  return out;
}
function haystack(n) {
  const d = n.data || {}, out = [n.label, n.kind];
  for (const k of ["text", "command", "description", "result", "reply", "error", "note", "instructions", "name", "body"]) out.push(text(d[k]));
  for (const e of n.evs) if (e.data) { out.push(text(e.data.reply), text(e.data.result), text(e.data.error)); if (Array.isArray(e.data.new_items)) for (const it of e.data.new_items) out.push(text(it.text)); }
  return out.join("\n").toLowerCase();
}
function matches(n) {
  if (state.filters.errors && !hasProblem(n)) return false;
  if (!state.query) return true;
  return haystack(n).includes(state.query) || n.children.some(matches);
}

function title(n) {
  const d = n.data || {};
  switch (n.kind) {
    case "task": return oneLine(text(d.text)) || (isMeta(d.text) ? "task" : "task");
    case "step": return "Step " + n.step;
    case "model": {
      const end = n.end && n.end.data || {};
      const calls = Array.isArray(end.calls) ? end.calls.length : 0;
      const what = d.purpose && d.purpose !== "main" ? d.purpose + " call" : "model call";
      const res = n.end ? (calls ? `→ ${calls} tool call${calls > 1 ? "s" : ""}` : end.reply && !isMeta(end.reply) ? "→ " + oneLine(end.reply, 80) : "→ reply") : "…";
      return `${what}${n.call ? " #" + n.call : ""} ${res}`;
    }
    case "tool": {
      const c = text(d.command) || text(n.start && n.start.data && n.start.data.command);
      if (c) return oneLine(c);
      const arg = firstArg(d.arguments);
      return (d.name || "tool") + (arg ? " " + oneLine(arg, 100) : "") + (isMeta(d.command) ? " (command not recorded)" : "");
    }
    case "worker": return `worker ${d.id || ""}: ${oneLine(text(d.name), 80) || "task"}`;
    case "mcp": return `${d.server || "mcp"} · ${d.tool || "call"}`;
    case "compaction": return `compaction (${d.reason || ""})`;
    case "phase": return d.phase || "phase";
    case "error": return oneLine(text(d.error)) || "error";
  }
  if (n.label === "notice") return oneLine(text(d.text)) || "notice";
  if (n.label === "permission") return `permission ${d.answer || ""}: ${oneLine(text(d.description), 90)}`;
  if (n.label === "transcript") return d.restored ? "transcript restored" : "transcript edit adopted";
  if (n.label === "retry") return `retry in ${dur(d.wait_ms)}: ${oneLine(text(d.reason), 80)}`;
  return n.label || n.kind;
}
// The first string argument of a call (a worker's read_file path), for its row.
function firstArg(a) {
  if (typeof a !== "string" || !a) return "";
  try { const v = JSON.parse(a); for (const x of Object.values(v || {})) if (typeof x === "string") return x; } catch (e) { /* not JSON */ }
  return "";
}
function metaText(n) {
  const d = n.data || {}, end = n.end && n.end.data || {};
  const parts = [];
  if (n.kind === "task" && n.end) { const x = n.end.data || {}; parts.push(num(x.input_tokens) + " in", num(x.output_tokens) + " out"); }
  if (n.kind === "model" && end.usage) parts.push(num(end.usage.input) + "→" + num(end.usage.output));
  if (n.kind === "worker" && n.end) { if (end.status && end.status !== "ok") parts.push(end.status); if (end.requests) parts.push(end.requests + " call" + (end.requests > 1 ? "s" : "")); }
  if (n.kind === "tool" && n.data && n.data.state && n.data.state !== "completed") parts.push(n.data.state);
  if (n.kind === "tool" && n.end && n.end.data && n.end.data.state && n.end.data.state !== "completed") parts.push(n.end.data.state);
  const t = n.t1 != null ? n.t1 - n.t0 : null;
  if (n.unfinished) parts.push("no end recorded");
  else if (n.kind === "phase") parts.push(dur(n.evs[0].dur_ms));
  else if (!n.point && n.kind !== "event") parts.push(t != null ? dur(n.end ? n.end.dur_ms ?? t : t) : "running");
  return parts.filter(Boolean).join(" · ");
}

function flatten() {
  const rows = [];
  const walk = (n, level, tk) => {
    if (!visible(n) || !matches(n)) return;
    rows.push({ n, level, tk });
    const kids = n.kind === "task" ? n.children.slice().sort((a, b) => a.t0 - b.t0) : n.children;
    if ((state.open.has(n.id) || state.query) && kids.length) for (const c of kids) walk(c, level + 1, tk);
  };
  for (const tk of state.tasks) walk(tk, 0, tk);
  return rows;
}

// ---------- render ----------

function setView(v) {
  state.view = v;
  if (state.sid) history.replaceState(null, "", "#/s/" + state.sid + (v === "summary" ? "/summary" : ""));
  for (const b of document.querySelectorAll("[data-view]")) b.classList.toggle("on", b.dataset.view === v);
  $("wfView").hidden = v !== "waterfall"; $("sumView").hidden = v !== "summary";
  render();
}

function render() {
  state.rows = flatten();
  renderSummary();
  $("summary").hidden = state.view === "summary"; // the strip is one task's; the summary view is the session's
  if (state.view === "summary") { renderSummaryView(); return; }
  const wf = $("waterfall"), scrollTop = wf.scrollTop, atBottom = wf.scrollTop + wf.clientHeight >= wf.scrollHeight - 4;
  wf.replaceChildren();
  const frag = document.createDocumentFragment();
  for (const r of state.rows) frag.append(rowEl(r));
  wf.append(frag);
  const tk = selectedTask();
  renderAxis(tk);
  wf.onmouseleave = () => { const s = selectedTask(); if (state.axisTask !== s) renderAxis(s); };
  wf.scrollTop = $("live").checked && atBottom && tk && tk.running ? wf.scrollHeight : scrollTop;
  if (state.sel) { const s = findNode(state.sel); if (s) renderDetails(s); }
}

function selectedTask() {
  if (state.sel) { const r = state.rows.find((x) => x.n.id === state.sel); if (r) return r.tk; }
  return state.tasks[state.tasks.length - 1];
}
function pathTo(id) {
  const walk = (n, acc) => { const a = acc.concat(n); if (n.id === id) return a; for (const c of n.children) { const f = walk(c, a); if (f) return f; } return null; };
  for (const t of state.tasks) { const f = walk(t, []); if (f) return f; }
  return null;
}
function findNode(id) {
  const walk = (n) => { if (n.id === id) return n; for (const c of n.children) { const f = walk(c); if (f) return f; } return null; };
  for (const t of state.tasks) { const f = walk(t); if (f) return f; }
  return null;
}

function rowEl(r) {
  const n = r.n, row = el("div", `row level${Math.min(r.level, 3)}` + (n.id === state.sel ? " sel" : "") + (failed(n) ? " failed" : warned(n) ? " warned" : ""));
  row.setAttribute("role", "treeitem");
  const lab = el("div", "label");
  lab.style.paddingLeft = 8 + r.level * 12 + "px";
  const kids = n.children.length > 0;
  const tw = el("span", "twist", kids ? (state.open.has(n.id) || state.query ? "▾" : "▸") : "");
  if (kids) tw.addEventListener("click", (ev) => { ev.stopPropagation(); toggle(n.id); });
  lab.append(tw);
  const k = kindOf(n);
  lab.append(el("span", "kind k-" + k, n.delegated ? "agent tool" : n.kind === "event" ? n.label : k));
  lab.append(el("span", "name" + (n.kind === "tool" || n.kind === "mcp" ? " code" : ""), title(n)));
  lab.append(el("span", "meta", metaText(n)));
  row.append(lab);
  row.append(lane(n, r.tk));
  row.addEventListener("click", () => select(n.id));
  row.addEventListener("mouseenter", () => { if (state.axisTask !== r.tk) renderAxis(r.tk); });
  row.addEventListener("dblclick", () => kids && toggle(n.id));
  return row;
}

function lane(n, tk) {
  const l = el("div", "lane"), span = Math.max(tk.t1 - tk.t0, 1);
  for (let i = 1; i < 4; i++) { const g = el("div", "grid"); g.style.left = (i * 25) + "%"; l.append(g); }
  const x = ((n.t0 - tk.t0) / span) * 100;
  if (n.point) {
    const d = el("div", "d k-" + kindOf(n)); d.style.left = Math.min(Math.max(x, 0), 100) + "%"; l.append(d); return l;
  }
  const end = n.t1 != null ? n.t1 : n.kind === "event" ? n.t0 : Date.now();
  const b = el("div", "b k-" + kindOf(n) + (n.t1 == null && n.kind !== "event" ? " open" : "") + (n.kind !== "task" && n.kind !== "step" && failed(n) ? " failed" : ""));
  b.style.left = Math.min(Math.max(x, 0), 100) + "%";
  b.style.width = Math.max(((end - n.t0) / span) * 100, 0.25) + "%";
  b.title = dur(end - n.t0);
  l.append(b);
  return l;
}

// Each task's bars are drawn on that task's own time scale, so the axis follows the task under the pointer, else
// the selected one, and says which it is.
function renderAxis(tk) {
  const a = $("axis"); a.replaceChildren();
  state.axisTask = tk;
  $("axisOf").textContent = tk && state.tasks.length > 1 ? "· times of task " + (state.tasks.indexOf(tk) + 1) : "";
  if (!tk) return;
  const span = tk.t1 - tk.t0, narrow = a.clientWidth < 240;
  for (let i = 0; i <= 4; i++) {
    if (narrow && i % 4) continue; // only 0 and the end fit
    const s = el("span", "", i === 0 ? "0" : dur((span * i) / 4)); s.style.left = i * 25 + "%";
    if (i === 0) s.style.transform = "none"; else if (i === 4) s.style.transform = "translateX(-100%)";
    a.append(s);
  }
}

function renderSummary() {
  const s = $("summary"); s.replaceChildren();
  const tk = selectedTask(); if (!tk) return;
  const add = (label, v, bad) => { const x = el("span", bad ? "bad" : ""); x.append(label + " "); x.append(el("b", "", v)); s.append(x); };
  const all = [];
  const walk = (n) => { all.push(n); n.children.forEach(walk); };
  walk(tk);
  const models = all.filter((n) => n.kind === "model"), tools = all.filter((n) => n.kind === "tool");
  const errs = problems(tk).filter(failed), warns = problems(tk).filter(warned);
  const d = tk.data || {}, end = tk.end && tk.end.data || {};
  add("Task", (state.tasks.indexOf(tk) + 1) + " of " + state.tasks.length);
  add("Status", tk.running ? "running" : tk.outcome || "", failedOutcome(tk.outcome));
  add("Time", dur(tk.end ? tk.end.dur_ms : Date.now() - tk.t0));
  if (d.model) add("Model", (d.provider ? d.provider + "/" : "") + d.model);
  add("Model calls", models.length);
  add("Tool calls", tools.length);
  if (end.input_tokens !== undefined) add("Tokens", num(end.input_tokens) + " in / " + num(end.output_tokens) + " out");
  if (end.cost_usd) add("Cost", "$" + Number(end.cost_usd).toFixed(4));
  if (d.context_window && end.context) add("Context", num(end.context) + " / " + num(d.context_window));
  if (errs.length) add("Failures", errs.length, true);
  if (warns.length) add("Recovered", warns.length);
  if (d.level) add("Level", d.level);
}

function toggle(id) { if (state.open.has(id)) state.open.delete(id); else state.open.add(id); render(); }
function select(id) {
  if (state.view !== "waterfall") setView("waterfall");
  state.sel = id;
  const want = "#/s/" + state.sid + "/e/" + encodeURIComponent(id);
  if (location.hash !== want) history.replaceState(null, "", want);
  for (const r of $("waterfall").children) r.classList.remove("sel");
  const i = state.rows.findIndex((r) => r.n.id === id);
  if (i >= 0) { $("waterfall").children[i].classList.add("sel"); $("waterfall").children[i].scrollIntoView({ block: "nearest" }); }
  renderSummary(); renderAxis(selectedTask());
  const n = findNode(id); if (n) renderDetails(n);
}

// ---------- details ----------

function sec(title, ...kids) { const s = el("section", "sec"); s.append(el("h3", "", title)); for (const k of kids) if (k) s.append(k); return s; }
function kv(pairs) {
  const dl = el("dl", "kv");
  for (const [k, v] of pairs) { if (v === undefined || v === null || v === "") continue; dl.append(el("dt", "", k)); dl.append(el("dd", "", v)); }
  return dl.children.length ? dl : null;
}
function block(v, cls, ansi) {
  if (isMeta(v)) return el("div", "muted", metaNote(v));
  const s = text(v);
  if (!s) return null;
  const p = el("pre", cls || "");
  if (ansi) renderAnsi(p, s); else p.textContent = s;
  return p;
}
function collapsible(label, node, open) { if (!node) return null; const d = el("details"); if (open) d.open = true; d.append(el("summary", "", label)); d.append(node); return d; }

function itemsEl(items) {
  if (!Array.isArray(items) || !items.length) return el("div", "muted", "nothing new");
  const wrap = el("div");
  for (const it of items) {
    const box = el("div", "item"), who = el("div", "who");
    who.append(el("span", "role", it.role || it.kind || "item"));
    who.append(" " + (it.kind && it.kind !== it.role ? it.kind + " · " : "") + bytes(it.bytes));
    box.append(who);
    const t = block(it.text);
    if (t) box.append(t); else if (!isMeta(it.text)) box.append(el("div", "muted", "no visible text (tool plumbing or reasoning)"));
    if (it.raw && !isMeta(it.raw)) box.append(collapsible("raw item", block(it.raw)));
    wrap.append(box);
  }
  return wrap;
}

function renderDetails(n) {
  const box = $("details"); box.replaceChildren();
  const head = el("div", "dh");
  head.append(el("h2", "", title(n)));
  const badges = el("div", "badges");
  const badge = (t, cls) => badges.append(el("span", "badge " + (cls || ""), t));
  badge(n.delegated ? "agent tool" : n.kind === "event" ? n.label : n.kind);
  if (n.outcome) badge(n.outcome, n.outcome);
  else if (!n.point && n.t1 == null && n.kind !== "event") badge("running");
  const ms = n.end ? n.end.dur_ms : n.kind === "phase" ? n.evs[0].dur_ms : n.t1 != null ? n.t1 - n.t0 : null;
  if (ms != null && !n.point) badge(dur(ms));
  if (n.step) badge("step " + n.step);
  if (n.call) badge("call " + n.call);
  badge(new Date(n.t0).toLocaleTimeString([], { hour12: false }) + "." + String(new Date(n.t0).getMilliseconds()).padStart(3, "0"));
  head.append(badges);
  const tabs = el("div", "tabs");
  for (const [id, label] of [["details", "Details"], ["raw", "Raw JSON"]]) {
    const b = el("button", state.tab === id ? "on" : "", label); b.type = "button";
    b.addEventListener("click", () => { state.tab = id; renderDetails(n); });
    tabs.append(b);
  }
  head.append(tabs);
  box.append(head);
  const body = el("div", "db");
  if (state.tab === "raw") body.append(block(JSON.stringify(n.evs.length ? n.evs : n, null, 2)) || el("div", "muted", "no events"));
  else detailsFor(n, body);
  box.append(body);
}

function detailsFor(n, body) {
  const d = n.data || {}, end = n.end && n.end.data || {};
  switch (n.kind) {
    case "task": {
      body.append(sec("Message", block(d.text)));
      body.append(sec("Run", kv([["Provider", d.provider], ["Model", d.model], ["API", d.api_type], ["Auth", d.auth], ["Mode", d.mode],
        ["Effort", d.effort], ["Sandbox", d.sandbox], ["Command env", d.bash_env], ["Context window", num(d.context_window)],
        ["Delegated agent", d.delegated ? "yes" : ""], ["Folder", d.workdir], ["Transcript items", num(d.items)], ["Trace level", d.level]])));
      if (n.end) {
        body.append(sec("Result", kv([["Turns", num(end.turns)], ["Input tokens", num(end.input_tokens)], ["Cached", num(end.cached_tokens)],
          ["Output tokens", num(end.output_tokens)], ["Cost", end.cost_usd ? "$" + Number(end.cost_usd).toFixed(4) : ""],
          ["Context now", num(end.context)], ["Commands", num(end.bash_calls)]])));
        if (end.error) body.append(sec("Error", block(end.error, "err")));
        if (end.reply) body.append(sec("Reply", block(end.reply)));
      }
      return;
    }
    case "step": {
      const kids = n.children;
      body.append(sec("Step", kv([["Model calls", kids.filter((c) => c.kind === "model").length], ["Tool calls", kids.filter((c) => c.kind === "tool").length],
        ["Failures", kids.filter(failed).length || ""], ["Duration", dur(n.t1 - n.t0)]])));
      return;
    }
    case "model": {
      const errs = n.evs.filter((e) => e.type === "attempt_error"), retries = n.evs.filter((e) => e.type === "retry");
      body.append(sec("Request", kv([["Purpose", d.purpose], ["Items sent", num(d.items)], ["New since last call", Array.isArray(d.new_items) ? num(d.new_items.length) : ""],
        ["Tools", Array.isArray(d.tools) ? d.tools.join(", ") : ""], ["Instructions", d.instructions_sha ? "sha " + d.instructions_sha + (d.instructions ? "" : " (unchanged)") : ""]])));
      if (d.instructions !== undefined) body.append(collapsible("Instructions", block(d.instructions)));
      body.append(sec("Sent (new items)", itemsEl(d.new_items)));
      if (n.end) {
        const u = end.usage || {};
        body.append(sec("Usage", kv([["Input", num(u.input)], ["Cached", num(u.cached)], ["Cache write", u.cache_write ? num(u.cache_write) : ""],
          ["Output", num(u.output)], ["Reported cost", u.cost_usd ? "$" + u.cost_usd : ""], ["Cut off", end.incomplete ? "yes (output limit)" : ""]])));
        if (end.error) body.append(sec("Error", block(end.error, "err")));
        if (end.refusal) body.append(sec("Refusal", block(end.refusal, "err")));
        if (end.reply && text(end.reply)) body.append(sec("Reply", block(end.reply)));
        else if (isMeta(end.reply)) body.append(sec("Reply", block(end.reply)));
        if (Array.isArray(end.calls) && end.calls.length) {
          const w = el("div");
          for (const c of end.calls) {
            w.append(el("div", "who", (c.name || "") + (c.id && !isMeta(c.id) ? " · " + c.id : "")));
            let a = c.arguments; try { if (typeof a === "string") a = JSON.stringify(JSON.parse(a), null, 2); } catch (_) {}
            w.append(block(a) || el("div", "muted", "no arguments"));
          }
          body.append(sec("Tool calls", w));
        }
        if (Array.isArray(end.new_items) && end.new_items.length) body.append(collapsible("Received items", itemsEl(end.new_items)));
      } else body.append(el("div", "muted", "waiting for the response…"));
      if (errs.length || retries.length) {
        const w = el("div");
        for (const e of n.evs) {
          if (e.type === "attempt_error") {
            const x = e.data || {};
            w.append(el("div", "who", `attempt ${e.attempt || ""}` + (x.status ? ` · HTTP ${x.status}` : "") + (x.code ? ` · ${x.code}` : "")));
            w.append(block(x.error, "err")); if (x.body) w.append(collapsible("response body", block(x.body)));
          } else if (e.type === "retry") w.append(el("div", "who", `retry after ${dur((e.data || {}).wait_ms)}`));
        }
        body.append(sec("Attempts", w));
      }
      return;
    }
    case "tool": {
      if (n.delegated) {
        body.append(sec("Agent tool", kv([["Tool", d.name], ["State", d.state], ["Id", d.id], ["Parent", d.parent]])));
        if (d.description) body.append(sec("Description", block(d.description)));
        if (d.command) body.append(sec("Command", block(d.command)));
        if (d.result) body.append(sec("Result", block(d.result, "", true)));
        return;
      }
      const s = n.start && n.start.data || {};
      body.append(sec("Call", kv([["Tool", s.name], ["Call id", text(s.id)], ["State", end.state], ["Output", end.result_chars !== undefined ? num(end.result_chars) + " characters" : ""]])));
      if (s.description) body.append(sec("Description", block(s.description)));
      if (s.command !== undefined) body.append(sec("Command", block(s.command)));
      else body.append(sec("Arguments", block(s.arguments)));
      if (n.end) {
        body.append(sec("Result (as the model saw it)", block(end.result, failedOutcome(n.outcome) ? "err" : "", true)));
        if (end.output_file) body.append(sec("Full output", outputLoader(end.output_file, end.output_bytes)));
      } else body.append(notDone(n));
      return;
    }
    case "worker": {
      const u = end.usage || {};
      body.append(sec("Worker", kv([["Worker", d.id], ["Name", text(d.name)], ["Status", end.status], ["Model calls", end.requests],
        ["Tokens", end.usage ? num(u.input) + " in · " + num(u.output) + " out" : ""], ["Cost", u.cost_usd ? "$" + u.cost_usd.toFixed(4) : ""]])));
      if (d.prompt !== undefined) body.append(sec("Assigned task", block(d.prompt)));
      if (n.end) {
        body.append(sec("Findings (returned to the coordinator)", block(end.output, failedOutcome(n.outcome) ? "err" : "", true)));
        if (end.partial_output) body.append(sec("Partial output", block(end.partial_output, "", true)));
      } else body.append(notDone(n));
      return;
    }
    case "mcp": {
      body.append(sec("MCP call", kv([["Server", d.server], ["Tool", d.tool], ["Transport", text(d.transport)],
        ["Tool error", n.end ? (end.is_error ? "yes" : "no") : ""], ["Output", end.result_chars !== undefined ? num(end.result_chars) + " characters" : ""]])));
      if (d.arguments !== undefined) body.append(sec("Arguments", block(d.arguments)));
      if (end.error) body.append(sec("Error", block(end.error, "err")));
      if (n.end && !end.error) body.append(sec("Result (printed to the command)", block(end.result, failedOutcome(n.outcome) ? "err" : "", true)));
      else if (!n.end) body.append(notDone(n));
      return;
    }
    case "compaction": {
      body.append(sec("Compaction", kv([["Reason", d.reason], ["Tokens before", num(d.tokens_before)], ["Tokens after", num(end.tokens_after)],
        ["Items before", num(d.items_before)], ["Items after", num(end.items_after)], ["Changed", n.end ? (end.changed ? "yes" : "no") : ""]])));
      if (end.error) body.append(sec("Error", block(end.error, "err")));
      return;
    }
    case "phase": {
      const e = n.evs[0];
      body.append(sec("Timing", kv([["Phase", d.phase], ["Duration", dur(e.dur_ms)], ["Outcome", e.outcome], ["Bytes", d.bytes ? bytes(d.bytes) : ""],
        ["Attempt", e.attempt], ["Worker", e.worker]])));
      body.append(el("div", "muted", "Timing spans can overlap; do not add them up as task time."));
      return;
    }
  }
  const pairs = [];
  for (const [k, v] of Object.entries(d)) if (typeof v !== "object" || v === null) pairs.push([k, String(v)]);
  if (pairs.length) body.append(sec(n.label || "Event", kv(pairs)));
  for (const [k, v] of Object.entries(d)) if (typeof v === "object" && v !== null) body.append(sec(k, block(v)));
  if (d.text) body.append(sec("Text", block(d.text)));
  if (d.description) body.append(sec("Description", block(d.description)));
  if (d.body) body.append(sec("Response body", block(d.body)));
}

function notDone(n) {
  return el("div", "muted", n.unfinished ? "No end was recorded: it stopped before finishing (killed by a timeout, interrupted, or the process exited)." : "running…");
}

function outputLoader(path, size) {
  const name = String(path).split("/").pop();
  const w = el("div");
  w.append(el("div", "who", name + (size ? " · " + bytes(size) : "")));
  const b = el("button", "linkbtn", "Load full output"); b.type = "button";
  b.addEventListener("click", async () => {
    b.disabled = true; b.textContent = "Loading…";
    try {
      const r = await fetch(`/api/sessions/${encodeURIComponent(state.sid)}/outputs/${encodeURIComponent(name)}`, { credentials: "same-origin" });
      const t = await r.text();
      const p = el("pre"); renderAnsi(p, r.ok ? t : "could not load: " + t); b.replaceWith(p);
    } catch (e) { b.textContent = "could not load"; }
  });
  w.append(b);
  return w;
}

// Minimal SGR colors for command output: escape codes become classes on text spans.
function renderAnsi(pre, s) {
  const re = /\x1b\[([0-9;]*)m/g;
  let last = 0, cls = new Set(), m;
  const push = (t) => { if (!t) return; const sp = el("span", [...cls].join(" "), t); pre.append(sp); };
  while ((m = re.exec(s))) {
    push(s.slice(last, m.index)); last = re.lastIndex;
    for (const c of (m[1] || "0").split(";").map(Number)) {
      if (c === 0) cls = new Set();
      else if (c === 1) cls.add("ansi-b"); else if (c === 2) cls.add("ansi-d"); else if (c === 3) cls.add("ansi-i"); else if (c === 4) cls.add("ansi-u");
      else if (c >= 30 && c <= 37) { for (const x of [...cls]) if (/^a3\d$/.test(x)) cls.delete(x); cls.add("a" + c); }
      else if (c >= 90 && c <= 97) { for (const x of [...cls]) if (/^a3\d$/.test(x)) cls.delete(x); cls.add("a" + (c - 60)); }
      else if (c === 39) for (const x of [...cls]) if (/^a3\d$/.test(x)) cls.delete(x);
    }
  }
  push(s.slice(last).replace(/\x1b\[[0-9;?]*[A-Za-z]/g, ""));
}

// ---------- input ----------

function moveSel(delta) {
  if (!state.rows.length) return;
  let i = state.rows.findIndex((r) => r.n.id === state.sel);
  i = i < 0 ? 0 : Math.min(Math.max(i + delta, 0), state.rows.length - 1);
  select(state.rows[i].n.id);
}
function nextProblem() {
  const i = state.rows.findIndex((r) => r.n.id === state.sel);
  const all = [];
  const walk = (n, tk) => { all.push(n); if (failed(n)) { state.open.add(tk.id); } n.children.forEach((c) => walk(c, tk)); };
  for (const tk of state.tasks) walk(tk, tk);
  const bad = all.filter((n) => n.kind !== "task" && n.kind !== "step" && n.kind !== "phase" && failed(n));
  if (!bad.length) return;
  for (const n of all) if (n.children.some(hasProblem)) state.open.add(n.id);
  render();
  const ids = state.rows.map((r) => r.n.id);
  const after = bad.map((n) => ids.indexOf(n.id)).filter((x) => x > i);
  const pick = after.length ? after[0] : ids.indexOf(bad[0].id);
  if (pick >= 0) select(ids[pick]);
}

document.addEventListener("DOMContentLoaded", () => {
  $("sessionFilter").addEventListener("input", renderSessions);
  let t = 0;
  $("search").addEventListener("input", () => { clearTimeout(t); t = setTimeout(() => { state.query = $("search").value.trim().toLowerCase(); render(); }, 120); });
  for (const b of $("filters").querySelectorAll("[data-filter]")) {
    b.addEventListener("click", () => { const f = b.dataset.filter; state.filters[f] = !state.filters[f]; b.classList.toggle("on", state.filters[f]); render(); });
  }
  $("live").addEventListener("change", () => { if ($("live").checked) startLive(); else stopLive(); });
  for (const b of document.querySelectorAll("[data-view]")) b.addEventListener("click", () => setView(b.dataset.view));
  $("waterfall").addEventListener("keydown", (e) => {
    const n = state.sel && findNode(state.sel);
    if (e.key === "ArrowDown" || e.key === "j") { moveSel(1); e.preventDefault(); }
    else if (e.key === "ArrowUp" || e.key === "k") { moveSel(-1); e.preventDefault(); }
    else if (e.key === "ArrowRight" && n && n.children.length && !state.open.has(n.id)) { toggle(n.id); e.preventDefault(); }
    else if (e.key === "ArrowLeft" && n && state.open.has(n.id)) { toggle(n.id); e.preventDefault(); }
    else if (e.key === "e") { nextProblem(); e.preventDefault(); }
  });
  window.addEventListener("hashchange", () => {
    const [, id, ev] = location.hash.match(/^#\/s\/([^/]+)(?:\/e\/(.+))?$/) || [];
    if (ev) state.want = decodeURIComponent(ev);
    if (id && id !== state.sid) selectSession(id); else if (ev) build(false);
    else if (location.hash.startsWith("#/w/")) loadSessions();
  });
  loadSessions();
  setInterval(() => { if ($("live").checked) api("/api/sessions").then((s) => { state.sessions = s; renderSessions(); if (!state.sid && state.wdir) pickFolder(); }).catch(() => {}); }, 10000);
});
