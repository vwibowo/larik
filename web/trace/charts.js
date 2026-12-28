// Summary view of the trace inspector: the session at a glance. Charts are SVG built with the DOM (no HTML from the
// trace), each with a hover tooltip, direct labels and a table view. Uses app.js's state and helpers.
"use strict";

const SVG = "http://www.w3.org/2000/svg";
function svg(tag, attrs) {
  const e = document.createElementNS(SVG, tag);
  for (const [k, v] of Object.entries(attrs || {})) e.setAttribute(k, String(v));
  return e;
}

// One tooltip for the page; its text is set with textContent only.
let tip;
function showTip(ev, lines) {
  if (!tip) { tip = el("div", "viz-tip"); tip.setAttribute("role", "tooltip"); document.body.append(tip); }
  tip.replaceChildren(...lines.map((l, i) => el("div", i ? "" : "tt", l)));
  tip.hidden = false;
  const x = Math.min(ev.clientX + 14, window.innerWidth - tip.offsetWidth - 8);
  const y = Math.min(ev.clientY + 14, window.innerHeight - tip.offsetHeight - 8);
  tip.style.left = x + "px"; tip.style.top = y + "px";
}
function hideTip() { if (tip) tip.hidden = true; }
function hover(node, lines) {
  node.addEventListener("pointermove", (e) => showTip(e, lines));
  node.addEventListener("pointerleave", hideTip);
  node.setAttribute("tabindex", "0");
  node.addEventListener("focus", () => { const r = node.getBoundingClientRect(); showTip({ clientX: r.right, clientY: r.top }, lines); });
  node.addEventListener("blur", hideTip);
}

// A bar with a 4px rounded data end and a square base: up for columns, right for horizontal bars.
function barPath(x, y, w, h, dir) {
  const r = Math.min(4, dir === "up" ? w / 2 : h / 2, dir === "up" ? h : w);
  if (w <= 0 || h <= 0) return "";
  if (dir === "up") return `M${x},${y + h}V${y + r}Q${x},${y} ${x + r},${y}H${x + w - r}Q${x + w},${y} ${x + w},${y + r}V${y + h}Z`;
  return `M${x},${y}H${x + w - r}Q${x + w},${y} ${x + w},${y + r}V${y + h - r}Q${x + w},${y + h} ${x + w - r},${y + h}H${x}Z`;
}

function niceMax(v) {
  if (v <= 0) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(v))), n = v / p;
  return [1, 2, 3, 4, 5, 6, 8, 10].find((m) => n <= m) * p;
}
function short(n) {
  if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e7 ? 0 : 1) + "M";
  if (n >= 1e3) return (n / 1e3).toFixed(n >= 1e4 ? 0 : 1) + "k";
  return String(Math.round(n));
}

function card(title, sub) {
  const c = el("section", "viz-card");
  c.append(el("h3", "", title));
  if (sub) c.append(el("p", "viz-sub", sub));
  return c;
}
function tableView(head, rows, onRow) {
  const d = el("details", "viz-table");
  d.append(el("summary", "", "Table"));
  const t = el("table"), tr = el("tr");
  for (const h of head) tr.append(el("th", "", h));
  t.append(el("thead")); t.tHead.append(tr);
  const tb = el("tbody");
  rows.forEach((r, i) => {
    const row = el("tr");
    for (const c of r) row.append(el("td", "", c));
    if (onRow) { row.classList.add("link"); row.addEventListener("click", () => onRow(i)); }
    tb.append(row);
  });
  t.append(tb); d.append(t);
  return d;
}
function legend(items) {
  const l = el("div", "viz-legend");
  for (const [name, cls] of items) { const i = el("span", "li"); i.append(el("span", "sw " + cls)); i.append(name); l.append(i); }
  return l;
}

function allNodes() {
  const out = [];
  const walk = (n, tk) => { out.push({ n, tk }); n.children.forEach((c) => walk(c, tk)); };
  for (const tk of state.tasks) walk(tk, tk);
  return out;
}
function spanMs(n) { return n.end ? n.end.dur_ms : n.t1 != null ? n.t1 - n.t0 : Date.now() - n.t0; }

function renderSummaryView() {
  const box = $("sumView");
  box.replaceChildren();
  if (!state.tasks.length) return;
  const nodes = allNodes();
  const models = nodes.filter((x) => x.n.kind === "model"), tools = nodes.filter((x) => x.n.kind === "tool");
  const fails = nodes.filter((x) => x.n.kind !== "task" && x.n.kind !== "step" && x.n.kind !== "phase" && (failed(x.n) || x.n.kind === "error"));
  let inTok = 0, outTok = 0, cost = 0, wall = 0;
  for (const tk of state.tasks) {
    const e = tk.end && tk.end.data || {};
    inTok += e.input_tokens || 0; outTok += e.output_tokens || 0; cost += e.cost_usd || 0;
    wall += tk.end ? tk.end.dur_ms : Date.now() - tk.t0;
  }

  // KPI row: headline numbers are tiles, not charts.
  const kpis = el("div", "kpis");
  const tile = (label, value, note, bad) => {
    const t = el("div", "kpi" + (bad ? " bad" : ""));
    t.append(el("div", "kl", label)); t.append(el("div", "kv", value)); if (note) t.append(el("div", "kn", note));
    kpis.append(t);
  };
  tile("Tasks", num(state.tasks.length), state.tasks.some((t) => t.running) ? "one running" : "");
  tile("Time", dur(wall), "sum of task times");
  tile("Model calls", num(models.length), num(nodes.filter((x) => x.n.kind === "event" && x.n.label === "retry").length) + " retries");
  tile("Tool calls", num(tools.length), num(tools.filter((x) => failed(x.n)).length) + " failed");
  tile("Tokens", short(inTok) + " in", short(outTok) + " out");
  if (cost) tile("Cost", "$" + cost.toFixed(4), "reported or estimated");
  tile("Failures", num(fails.filter((x) => failed(x.n)).length), "", fails.some((x) => failed(x.n)));
  box.append(kpis);

  box.append(promptChart(models));
  box.append(timeChart());
  box.append(slowChart(nodes));
  box.append(failureTable(fails));
}

// Prompt size per model call: the request's input tokens as the API reported them, in call order.
function promptChart(models) {
  const c = card("Prompt size per model call", "Input tokens each request sent, as the API reported them. Compaction and subagent calls are marked.");
  const data = models.map((x, i) => ({ i, x, v: (x.n.end && x.n.end.data && x.n.end.data.usage || {}).input || 0,
    purpose: (x.n.data || {}).purpose || "main" }));
  const cls = (d) => d.purpose === "compaction" ? "s2" : d.purpose === "subagent" ? "s3" : "s1";
  if (!data.some((d) => d.v > 0)) { c.append(el("div", "muted", "No token counts reported yet.")); return c; }
  const win = Math.max(0, ...state.tasks.map((t) => (t.data || {}).context_window || 0));
  const peak = Math.max(...data.map((d) => d.v));
  const showWin = win > 0 && peak >= win * 0.25; // a far-off window would flatten every bar to nothing
  const max = niceMax(showWin ? win : peak);
  const W = 640, H = 210, L = 44, R = 8, T = 20, B = 24, pw = W - L - R, ph = H - T - B;
  const s = svg("svg", { viewBox: `0 0 ${W} ${H}`, class: "viz", role: "img", "aria-label": "Input tokens per model call" });
  for (let k = 0; k <= 4; k++) {
    const y = T + ph - (ph * k) / 4;
    s.append(svg("line", { x1: L, x2: W - R, y1: y, y2: y, class: "grid" }));
    const t = svg("text", { x: L - 6, y: y + 3, class: "tick", "text-anchor": "end" }); t.textContent = short((max * k) / 4); s.append(t);
  }
  const step = pw / data.length, bw = Math.max(2, Math.min(28, step - 2));
  data.forEach((d, j) => {
    const h = (d.v / max) * ph, x = L + j * step + (step - bw) / 2;
    const g = svg("g", { class: "hit" });
    g.append(svg("rect", { x: L + j * step, y: T, width: step, height: ph, class: "hitbox" }));
    g.append(svg("path", { d: barPath(x, T + ph - h, bw, h, "up"), class: cls(d) }));
    hover(g, [`Call ${d.x.n.call || j + 1} · task ${state.tasks.indexOf(d.x.tk) + 1}`, `${num(d.v)} input tokens`, d.purpose]);
    g.addEventListener("click", () => select(d.x.n.id));
    s.append(g);
  });
  const pi = data.findIndex((d) => d.v === peak); // label the peak only
  const lx = L + pi * step + step / 2, ly = T + ph - (peak / max) * ph - 4;
  const pl = svg("text", { x: lx, y: ly, class: "dl", "text-anchor": lx > W - 60 ? "end" : "middle" }); pl.textContent = "peak " + num(peak); s.append(pl);
  if (showWin) {
    const y = T + ph - (win / max) * ph;
    s.append(svg("line", { x1: L, x2: W - R, y1: y, y2: y, class: "ref" }));
    const t = svg("text", { x: W - R, y: y - 4, class: "dl", "text-anchor": "end" }); t.textContent = "context window " + num(win); s.append(t);
  }
  s.append(svg("line", { x1: L, x2: W - R, y1: T + ph, y2: T + ph, class: "axis" }));
  const xl = svg("text", { x: L, y: H - 6, class: "tick" }); xl.textContent = "first call"; s.append(xl);
  const xr = svg("text", { x: W - R, y: H - 6, class: "tick", "text-anchor": "end" }); xr.textContent = "latest call"; s.append(xr);
  const kinds = [["main", "s1"], ["compaction", "s2"], ["subagent", "s3"]].filter(([k]) => data.some((d) => d.purpose === k));
  if (kinds.length > 1) c.append(legend(kinds));
  c.append(s);
  if (win > 0 && !showWin) c.append(el("p", "viz-sub", `Peak ${num(peak)} of a ${num(win)}-token window (${((peak / win) * 100).toFixed(1)}%).`));
  c.append(tableView(["Call", "Task", "Purpose", "Input tokens"], data.map((d) => [String(d.x.n.call || ""), String(state.tasks.indexOf(d.x.tk) + 1), d.purpose, num(d.v)]),
    (i) => select(data[i].x.n.id)));
  return c;
}

// Where each task's time went: model calls, tool calls, and the rest (snapshots, saving, waits).
function timeChart() {
  const c = card("Where each task's time went", "Model calls and tool calls run one after another in a task; the rest is undo snapshots, saving and waits.");
  const rows = state.tasks.map((tk, i) => {
    let m = 0, t = 0;
    const walk = (n) => { if (n.kind === "model") m += spanMs(n); else if (n.kind === "tool" && !n.delegated) t += spanMs(n); else n.children.forEach(walk); };
    tk.children.forEach(walk);
    const total = tk.end ? tk.end.dur_ms : Date.now() - tk.t0;
    return { tk, i, m, t, o: Math.max(0, total - m - t), total, label: oneLine(text((tk.data || {}).text), 26) || "task " + (i + 1) };
  });
  const max = Math.max(...rows.map((r) => r.total), 1);
  const W = 640, rowH = 26, L = 180, R = 70, T = 4, H = T + rows.length * rowH + 4, pw = W - L - R;
  const s = svg("svg", { viewBox: `0 0 ${W} ${H}`, class: "viz", role: "img", "aria-label": "Time per task by kind" });
  rows.forEach((r, j) => {
    const y = T + j * rowH + 6, h = 14;
    const lab = svg("text", { x: L - 8, y: y + 11, class: "tick", "text-anchor": "end" }); lab.textContent = `${j + 1}. ${r.label}`; s.append(lab);
    let x = L;
    const parts = [["model calls", r.m, "s1"], ["tool calls", r.t, "s2"], ["other", r.o, "s3"]].filter((p) => p[1] > 0);
    parts.forEach(([name, v, cls], k) => {
      const w = (v / max) * pw, last = k === parts.length - 1, gw = last ? w : Math.max(0, w - 2); // 2px gap between segments
      const g = svg("g", { class: "hit" });
      g.append(svg(last ? "path" : "rect", last ? { d: barPath(x, y, gw, h, "right"), class: cls } : { x, y, width: gw, height: h, class: cls }));
      hover(g, [`Task ${j + 1}: ${name}`, dur(v) + ` (${((v / r.total) * 100).toFixed(0)}%)`]);
      s.append(g);
      x += w;
    });
    const t = svg("text", { x: x + 6, y: y + 11, class: "dl" }); t.textContent = dur(r.total); s.append(t);
  });
  c.append(legend([["model calls", "s1"], ["tool calls", "s2"], ["other", "s3"]]));
  c.append(s);
  c.append(tableView(["Task", "Model calls", "Tool calls", "Other", "Total"], rows.map((r) => [`${r.i + 1}. ${r.label}`, dur(r.m), dur(r.t), dur(r.o), dur(r.total)]),
    (i) => select(rows[i].tk.id)));
  return c;
}

// The slowest model and tool calls, largest first: where to look when a task was slow.
function slowChart(nodes) {
  const c = card("Slowest calls", "Model and tool calls, longest first. Select one to see it.");
  const list = nodes.filter((x) => (x.n.kind === "model" || x.n.kind === "tool") && x.n.t1 != null)
    .map((x) => ({ ...x, v: spanMs(x.n) })).sort((a, b) => b.v - a.v).slice(0, 10);
  if (!list.length) { c.append(el("div", "muted", "No finished calls yet.")); return c; }
  const max = list[0].v, W = 640, rowH = 24, L = 250, R = 70, H = list.length * rowH + 8, pw = W - L - R;
  const s = svg("svg", { viewBox: `0 0 ${W} ${H}`, class: "viz", role: "img", "aria-label": "Slowest calls" });
  list.forEach((x, j) => {
    const y = 4 + j * rowH + 5, h = 14, w = Math.max(2, (x.v / max) * pw);
    const g = svg("g", { class: "hit" });
    g.append(svg("rect", { x: 0, y: y - 5, width: W, height: rowH, class: "hitbox" }));
    const lab = svg("text", { x: L - 8, y: y + 11, class: "tick", "text-anchor": "end" });
    lab.textContent = `task ${state.tasks.indexOf(x.tk) + 1} · ` + oneLine(title(x.n), 30); g.append(lab);
    g.append(svg("path", { d: barPath(L, y, w, h, "right"), class: failed(x.n) ? "sbad" : "s1" }));
    const t = svg("text", { x: L + w + 6, y: y + 11, class: "dl" }); t.textContent = dur(x.v) + (failed(x.n) ? " · failed" : ""); g.append(t);
    hover(g, [title(x.n), dur(x.v), `task ${state.tasks.indexOf(x.tk) + 1}, step ${x.n.step || ""}`]);
    g.addEventListener("click", () => select(x.n.id));
    s.append(g);
  });
  c.append(s);
  c.append(tableView(["Call", "Kind", "Task", "Duration", "Outcome"], list.map((x) => [title(x.n), x.n.kind, String(state.tasks.indexOf(x.tk) + 1), dur(x.v), x.n.outcome || ""]),
    (i) => select(list[i].n.id)));
  return c;
}

// Every failure and failed attempt, in order, with what the API or the command said.
function failureTable(fails) {
  const c = card("Failures and failed attempts", fails.length ? "Select a row to open it in the waterfall." : "");
  if (!fails.length) { c.append(el("div", "muted", "Nothing failed in this session.")); return c; }
  const t = el("table", "viz-list"), hr = el("tr");
  for (const h of ["When", "Task", "What", "Detail"]) hr.append(el("th", "", h));
  t.append(el("thead")); t.tHead.append(hr);
  const tb = el("tbody");
  for (const x of fails.sort((a, b) => a.n.t0 - b.n.t0)) {
    const d = x.n.data || {}, end = x.n.end && x.n.end.data || {};
    const detail = x.n.kind === "error"
      ? [d.status ? "HTTP " + d.status : "", d.code, x.n.recovered ? "recovered by a retry" : ""].filter(Boolean).join(" · ")
      : [end.state || x.n.outcome, text(end.error)].filter(Boolean).join(" · ");
    const r = el("tr", "link");
    r.append(el("td", "", new Date(x.n.t0).toLocaleTimeString([], { hour12: false })));
    r.append(el("td", "", String(state.tasks.indexOf(x.tk) + 1)));
    r.append(el("td", "", (x.n.kind === "error" ? "attempt · " : x.n.kind + " · ") + oneLine(title(x.n), 70)));
    r.append(el("td", "", oneLine(detail, 90)));
    r.addEventListener("click", () => select(x.n.id));
    tb.append(r);
  }
  t.append(tb); c.append(t);
  return c;
}
