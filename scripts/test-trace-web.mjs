#!/usr/bin/env node
// Checks the trace inspector (`larik trace`) in a real browser: a loopback mock model asks for one command, a
// traced headless task runs against it in a temporary LARIK_HOME, and headless Chrome (over the DevTools protocol)
// loads the inspector and checks the waterfall, the details of the tool call, the Summary view, live following of a
// second task, and that the page logged no errors. A written "stress" session (long text, subagent workers, an MCP
// call that never ended, every row kind) then checks the layout at a wide and a narrow window: nothing overflows,
// labels fit their column, bars stay in their lane. No API key, network or personal configuration is used.
//
//   node scripts/test-trace-web.mjs --binary ./larik [--chrome /path/to/chrome]
import { spawn, execFileSync } from "node:child_process";
import { createServer } from "node:http";
import { mkdtempSync, writeFileSync, mkdirSync, readdirSync, cpSync, realpathSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const arg = (name, def) => { const i = process.argv.indexOf(name); return i > 0 ? process.argv[i + 1] : def; };
const larik = resolve(arg("--binary", "./larik"));
const chromePath = arg("--chrome", process.platform === "darwin"
  ? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" : "google-chrome");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const failures = [];
const check = (ok, what) => { console.log((ok ? "ok   " : "FAIL ") + what); if (!ok) failures.push(what); };

// A Chat Completions mock: per task, a 503, then a tool call, then a reply.
let calls = 0;
const mock = createServer((req, res) => {
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    const n = calls++ % 3;
    if (n === 0) { res.writeHead(503, { "Content-Type": "application/json" }); res.end('{"error":{"message":"busy"}}'); return; }
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    const model = JSON.parse(body).model;
    const chunk = (d) => res.write("data: " + JSON.stringify({ id: "x", object: "chat.completion.chunk", created: 0, model, ...d }) + "\n\n");
    if (n === 1) {
      chunk({ choices: [{ index: 0, delta: { role: "assistant", tool_calls: [{ index: 0, id: "call_1", type: "function",
        function: { name: "bash", arguments: JSON.stringify({ command: "echo traced-output; ls /no-such-dir", description: "Probe" }) } }] } }] });
      chunk({ choices: [{ index: 0, delta: {}, finish_reason: "tool_calls" }], usage: { prompt_tokens: 120, completion_tokens: 20, total_tokens: 140 } });
    } else {
      chunk({ choices: [{ index: 0, delta: { role: "assistant", content: "done" } }] });
      chunk({ choices: [{ index: 0, delta: {}, finish_reason: "stop" }], usage: { prompt_tokens: 200, completion_tokens: 5, total_tokens: 205 } });
    }
    res.end("data: [DONE]\n\n");
  });
});
await new Promise((r) => mock.listen(0, "127.0.0.1", r));

const home = mkdtempSync(join(tmpdir(), "larik-trace-home-")), work = mkdtempSync(join(tmpdir(), "larik-trace-work-"));
mkdirSync(home, { recursive: true });
writeFileSync(join(home, "config.json"), JSON.stringify({ provider: "mock", custom_providers: { mock: {
  api_base: `http://127.0.0.1:${mock.address().port}/v1`, models: [{ id: "m", context_window: 32768 }] } } }));
const env = { ...process.env, LARIK_HOME: home };
const runTask = (text, more = []) => new Promise((r) => spawn(larik, ["--trace", ...more, "-p", text], { cwd: work, env, stdio: "ignore" }).on("exit", r));

await runTask("first traced task");
const server = spawn(larik, ["trace", "--no-open"], { cwd: work, env });
let url = "";
server.stderr.on("data", (d) => { const m = String(d).match(/http:\/\/127\.0\.0\.1:\d+\/\?token=\S+/); if (m) url = m[0]; });
for (let i = 0; i < 50 && !url; i++) await sleep(100);
check(!!url, "larik trace printed an address");

const chrome = spawn(chromePath, ["--headless=new", "--remote-debugging-port=19334", "--user-data-dir=" + mkdtempSync(join(tmpdir(), "larik-trace-chrome-")), "about:blank"], { stdio: "ignore" });
let ws;
for (let i = 0; i < 80 && !ws; i++) {
  await sleep(150);
  try { const p = (await (await fetch("http://127.0.0.1:19334/json/list")).json()).find((x) => x.type === "page"); if (p) ws = new WebSocket(p.webSocketDebuggerUrl); } catch {}
}
await new Promise((r) => ws.addEventListener("open", r));
let id = 0; const pending = new Map(), errors = [];
ws.addEventListener("message", (m) => {
  const d = JSON.parse(m.data);
  if (d.id && pending.has(d.id)) { pending.get(d.id)(d.result); pending.delete(d.id); }
  if (d.method === "Runtime.exceptionThrown") errors.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text);
  if (d.method === "Runtime.consoleAPICalled" && d.params.type === "error") errors.push(d.params.args.map((a) => a.value ?? a.description).join(" "));
});
const send = (method, params = {}) => new Promise((r) => { const i = ++id; pending.set(i, r); ws.send(JSON.stringify({ id: i, method, params })); });
const js = async (e) => (await send("Runtime.evaluate", { expression: e, returnByValue: true, awaitPromise: true })).result.value;

try {
  await send("Runtime.enable");
  await send("Page.navigate", { url });
  await sleep(2000);
  const names = await js(`[...document.querySelectorAll('.row .name')].map(e => e.textContent)`);
  check(names.some((n) => n === "first traced task"), "the task row is shown");
  check(names.some((n) => n.includes("echo traced-output")), "the tool call row shows its command");
  check(await js(`document.querySelectorAll('.row.failed').length > 0`), "the failed command is marked");
  await js(`(() => { const t = [...document.querySelectorAll('.row')].find(r => r.textContent.includes('echo traced-output')); t.click(); })()`);
  await sleep(200);
  const det = await js(`document.getElementById('details').textContent`);
  check(det.includes("traced-output") && det.includes("No such file"), "the details show the command's output");
  await js(`document.querySelector('[data-view=summary]').click()`);
  await sleep(300);
  check(await js(`document.querySelectorAll('#sumView .viz-card').length`) === 4, "the Summary view has its four cards");
  check(await js(`document.querySelectorAll('#sumView svg.viz').length`) >= 3, "the Summary view draws its charts");
  await js(`document.querySelector('[data-view=waterfall]').click()`);
  await runTask("second traced task", ["-c"]);
  await sleep(1500);
  check((await js(`[...document.querySelectorAll('.row.level0 .name')].map(e => e.textContent)`)).includes("second traced task"),
    "a task run while the page is open appears (live)");

  // The stress session: a copy of the first session's folder with a written trace.
  const sessions = join(home, "sessions"), first = readdirSync(sessions).sort()[0], sid = "29991231-000000-stress";
  cpSync(join(sessions, first), join(sessions, sid), { recursive: true });
  writeFileSync(join(sessions, sid, "trace.jsonl"), stressTrace());
  const layout = `(() => {
    const o = [], vw = document.documentElement.clientWidth;
    if (document.documentElement.scrollWidth > vw + 1) o.push("the page scrolls sideways");
    const bar = document.querySelector(".bar"); if (bar.scrollWidth > bar.clientWidth + 1) o.push("the top bar overflows");
    const wf = document.getElementById("waterfall"); if (wf.scrollWidth > wf.clientWidth + 1) o.push("the waterfall scrolls sideways");
    for (const r of document.querySelectorAll(".row")) {
      const k = r.querySelector(".kind"), n = r.querySelector(".name"), l = r.querySelector(".lane"), b = l.querySelector(".b");
      if (k.scrollWidth > k.clientWidth + 1) o.push("kind label cut: " + k.textContent);
      if (n.getBoundingClientRect().width < 30) o.push("no room for the name of: " + n.textContent.slice(0, 30));
      if (b && b.getBoundingClientRect().right > l.getBoundingClientRect().right + 1) o.push("bar past its lane: " + n.textContent.slice(0, 30));
    }
    const ticks = [...document.querySelectorAll("#axis span")].map((s) => s.getBoundingClientRect());
    for (let i = 1; i < ticks.length; i++) if (ticks[i].left < ticks[i - 1].right) o.push("axis labels overlap");
    if (ticks.length && ticks[ticks.length - 1].right > document.getElementById("axis").getBoundingClientRect().right + 1) o.push("the last axis label is cut");
    return o;
  })()`;
  for (const [w, h] of [[1500, 900], [960, 760]]) {
    await send("Emulation.setDeviceMetricsOverride", { width: w, height: h, deviceScaleFactor: 1, mobile: false });
    await send("Page.navigate", { url: url.replace(/#.*$/, "") + "#/s/" + sid });
    await sleep(1500);
    await js(`(() => { const walk = (n) => { state.open.add(n.id); n.children.forEach(walk); }; state.tasks.forEach(walk); render(); })()`);
    await sleep(200);
    const problems = await js(layout);
    check(problems.length === 0, `the stress session lays out at ${w}px` + (problems.length ? ": " + [...new Set(problems)].join("; ") : ""));
  }
  const rows = await js(`state.rows.map((r) => r.level + " " + r.n.kind + " " + (document.querySelector('.row:nth-child(' + (state.rows.indexOf(r) + 1) + ') .meta') || {}).textContent)`);
  check(rows.some((r) => r.startsWith("3 mcp ") && r.includes("no end recorded")), "an MCP call that never ended is marked, inside its command");
  check(rows.filter((r) => r.startsWith("3 worker ")).length === 3, "subagent workers sit inside their subagents call");
  await send("Page.navigate", { url: url.replace(/#.*$/, "") + "#/w/" + encodeURIComponent(realpathSync(work) + "/some/subfolder") });
  await sleep(1500);
  check(await js(`state.sid !== ""`), "a folder link (#/w/, Larik Desktop's Trace pane) opens that folder's session");
  check(errors.length === 0, "no errors in the page" + (errors.length ? ": " + errors.join(" | ") : ""));
} finally {
  chrome.kill(); server.kill(); mock.close();
}
// stressTrace is a session trace with what has broken the layout before: long text and commands, nested workers,
// a failing worker, an MCP call with no end, events with long kind labels, and a second, short task.
function stressTrace() {
  const base = Date.parse("2030-01-01T00:00:00Z"), out = [];
  const ev = (ms, e) => out.push(JSON.stringify({ t: new Date(base + ms).toISOString(), ...e }));
  const long = "Investigate why the integration tests for the reconciliation service fail on CI ".repeat(3) + "x".repeat(150);
  ev(0, { task: "T1", type: "task_start", span: "T1.1", data: { text: long, level: "full", model: "a-very-long-model-name-".repeat(3), provider: "local", context_window: 262144 } });
  ev(5, { task: "T1", type: "model_start", span: "T1.2", step: 1, call: 1, data: { purpose: "main" } });
  ev(30, { task: "T1", type: "attempt_error", span: "T1.2", step: 1, call: 1, outcome: "error", data: { error: "HTTP 503", status: 503 } });
  ev(31, { task: "T1", type: "retry", step: 1, call: 1, data: { wait_ms: 500, reason: "y".repeat(200) } });
  ev(900, { task: "T1", type: "model_end", span: "T1.2", step: 1, call: 1, dur_ms: 895, outcome: "ok", data: { usage: { input: 182345, output: 1234 } } });
  ev(910, { task: "T1", type: "tool_start", span: "T1.3", step: 1, data: { name: "bash", command: "cd /w && " + "LONGFLAG".repeat(40) + " && larik mcp call github search" } });
  ev(950, { task: "T1", type: "mcp_start", span: "T1.p9.1", parent: "T1.3", data: { server: "github-enterprise-mirror", tool: "search_issues", arguments: "{}" } });
  ev(5910, { task: "T1", type: "tool_end", span: "T1.3", step: 1, dur_ms: 5000, outcome: "error", data: { name: "bash", state: "failed", result: "[killed after 5s timeout]" } });
  ev(5920, { task: "T1", type: "tool_start", span: "T1.4", step: 1, data: { name: "subagents" } });
  for (const w of [1, 2, 3]) {
    const s = "T1.w" + w, ok = w !== 3 ? "ok" : "error";
    ev(5925 + w, { task: "T1", type: "worker_start", span: s, parent: "T1.4", worker: w, step: 1, data: { id: String(w), name: "review the retry logic ".repeat(w), prompt: "p".repeat(300) } });
    ev(5930 + w, { task: "T1", type: "model_start", span: s + ".m", parent: s, worker: w, step: 1, call: 1, data: { purpose: "subagent" } });
    ev(6400 + w, { task: "T1", type: "model_end", span: s + ".m", parent: s, worker: w, step: 1, call: 1, dur_ms: 470, outcome: ok, data: { usage: { input: 900, output: 50 } } });
    ev(6600 + w, { task: "T1", type: "worker_end", span: s, worker: w, dur_ms: 700, outcome: ok, data: { status: ok, output: "found", requests: 1 } });
  }
  ev(7000, { task: "T1", type: "tool_end", span: "T1.4", step: 1, dur_ms: 1080, outcome: "ok", data: { name: "subagents", result: "{}" } });
  ev(7010, { task: "T1", type: "permission", step: 1, data: { answer: "allow", description: "w".repeat(200) } });
  ev(7030, { task: "T1", type: "delegated_tool", step: 1, data: { id: "d1", name: "Edit", state: "running", command: "edit file" } });
  ev(7300, { task: "T1", type: "delegated_tool", step: 1, data: { id: "d1", state: "completed", result: "ok" } });
  ev(7400, { task: "T1", type: "compaction_start", span: "T1.9", step: 2, data: { reason: "context_limit" } });
  ev(9400, { task: "T1", type: "compaction_end", span: "T1.9", step: 2, dur_ms: 2000, outcome: "ok", data: {} });
  ev(9410, { task: "T1", type: "transcript", step: 2, data: { adopted: true } });
  ev(9950, { task: "T1", type: "task_end", span: "T1.1", dur_ms: 9950, outcome: "ok", data: { input_tokens: 230000, output_tokens: 2000, context: 31000 } });
  ev(20000, { task: "T2", type: "task_start", span: "T2.1", data: { text: "hi", level: "full" } });
  ev(20500, { task: "T2", type: "task_end", span: "T2.1", dur_ms: 500, outcome: "ok", data: {} });
  return out.join("\n") + "\n";
}

if (failures.length) { console.log(`\n${failures.length} check(s) failed; LARIK_HOME was ${home}`); process.exit(1); }
console.log("\nall trace inspector checks passed");
process.exit(0);
