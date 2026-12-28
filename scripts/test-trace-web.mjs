#!/usr/bin/env node
// Checks the trace inspector (`larik trace`) in a real browser: a loopback mock model asks for one command, a
// traced headless task runs against it in a temporary LARIK_HOME, and headless Chrome (over the DevTools protocol)
// loads the inspector and checks the waterfall, the details of the tool call, the Summary view, live following of a
// second task, and that the page logged no errors. No API key, network or personal configuration is used.
//
//   node scripts/test-trace-web.mjs --binary ./larik [--chrome /path/to/chrome]
import { spawn, execFileSync } from "node:child_process";
import { createServer } from "node:http";
import { mkdtempSync, writeFileSync, mkdirSync } from "node:fs";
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
  check(errors.length === 0, "no errors in the page" + (errors.length ? ": " + errors.join(" | ") : ""));
} finally {
  chrome.kill(); server.kill(); mock.close();
}
if (failures.length) { console.log(`\n${failures.length} check(s) failed; LARIK_HOME was ${home}`); process.exit(1); }
console.log("\nall trace inspector checks passed");
process.exit(0);
