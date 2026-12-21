#!/usr/bin/env python3
"""Head-to-head benchmark: larik-rook vs opencode on the same model.

Real provider requests: every run uses the ChatGPT plan quota of the signed-in account.

Build first:  go build -o bin/larik-rook ./cmd/larik-rook
Dry run:      python3 scripts/bench/bench.py run --tasks t1 --reps 1 --cooldown 0
Full suite:   python3 scripts/bench/bench.py run
Summarize:    python3 scripts/bench/bench.py summarize scripts/bench/results/<stamp>

larik-rook reads reasoning effort only from ~/.larik-rook/config.json, and its ChatGPT token
rotates via atomic rename, so the token must stay in place. The runner therefore swaps that
config for the duration of the run and restores the original bytes on exit (also on Ctrl-C,
SIGTERM or a crash; a leftover backup is restored at the next start). opencode takes the
effort in the model string (provider/model#variant), so its config is never touched.
Standard library only.
"""
import argparse
import atexit
import json
import os
from pathlib import Path
import re
import shutil
import signal
import statistics
import subprocess
import sys
import tempfile
import threading
import time

HERE = Path(__file__).resolve().parent
REPO = HERE.parent.parent
FIXTURE = HERE / 'testdata' / 'fixture'
OVERLAYS = HERE / 'testdata' / 'overlays'
HIDDEN = HERE / 'testdata' / 'hidden'
LARIK_HOME = Path(os.environ.get('LARIK_ROOK_HOME') or Path.home() / '.larik-rook')
CONFIG = LARIK_HOME / 'config.json'
BACKUP = LARIK_HOME / 'config.json.bench-backup'

MODEL = 'gpt-6-luna'
EFFORT = 'medium'
TIMEOUT_S = 600

T5_TRACE = """panic: runtime error: index out of range [0] with length 0

goroutine 1 [running]:
invtool/internal/report.Summary({0x0?, 0x4ab7b4b0a010?, 0x0?})
\t/work/invtool/internal/report/report.go:21 +0x110
main.run({0x16f0f6da4?, 0x4ab7b4b220a0?}, 0x0)
\t/work/invtool/cmd/inv/main.go:50 +0x4bc
main.main()
\t/work/invtool/cmd/inv/main.go:20 +0xd8
exit status 2"""

TASKS = {
    't1': dict(kind='qa', prompt='Explain what the function ParseQuantity in internal/parse/parse.go does, '
               'including every kind of input it rejects. Do not modify any files.'),
    't2': dict(kind='fix-test', prompt='The test TestApplyDiscount in internal/store fails. Fix the bug in the code '
               '(not the test) so that `go test ./...` passes.'),
    't3': dict(kind='feature', prompt='Add a `-limit N` flag to the inv command (cmd/inv) that prints at most N items '
               'in the listing (0 means no limit; the summary line still covers all items). Add a unit test for '
               'the new behavior and make sure `go test ./...` passes.'),
    't4': dict(kind='rename', prompt='Rename the field Qty of model.Item to Quantity everywhere in this repository, '
               'and make sure the build and `go test ./...` still pass.'),
    't5': dict(kind='debug', prompt='Running `go run ./cmd/inv -file testdata/empty.csv` crashes with this panic:\n\n'
               + T5_TRACE + '\n\nFind the root cause and fix it so that an empty inventory prints a summary '
               'starting with "0 items". Make sure `go test ./...` passes.'),
    't6': dict(kind='read-heavy', prompt='Give an architecture summary of this repository: list every Go package '
               'with its responsibility, and describe which packages import which. Do not modify any files.'),
}
BASE_TESTS = 8  # number of `func Test` in the untouched fixture
BASE_OUTPUT = None  # filled lazily: `go run ./cmd/inv` output of the untouched fixture


# ---------------------------------------------------------------- config swap

class ConfigSwap:
    """Temporarily set reasoning_effort/debug_timings/auth in larik-rook's config; restore original bytes."""

    def __init__(self):
        self.original = None
        self.existed = False
        self.active = False

    def __enter__(self):
        recover_backup()
        self.existed = CONFIG.exists()
        self.original = CONFIG.read_bytes() if self.existed else b''
        BACKUP.write_bytes(self.original if self.existed else b'\0absent')
        self.base = json.loads(self.original) if self.existed and self.original.strip() else {}
        self.active = True
        atexit.register(self.restore)
        signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))
        self.set()
        return self

    def set(self, **extra):
        """Write the bench config (plus per-arm keys) over the user's base config."""
        cfg = dict(self.base, reasoning_effort=EFFORT, debug_timings=True, auth='chatgpt', **extra)
        tmp = CONFIG.with_name('.config.json.bench-tmp')
        tmp.write_text(json.dumps(cfg, indent=2) + '\n')
        os.chmod(tmp, 0o600)
        os.replace(tmp, CONFIG)

    def restore(self):
        if not self.active:
            return
        if self.existed:
            tmp = CONFIG.with_name('.config.json.bench-tmp')
            tmp.write_bytes(self.original)
            os.replace(tmp, CONFIG)
        elif CONFIG.exists():
            CONFIG.unlink()
        BACKUP.unlink(missing_ok=True)
        self.active = False

    def __exit__(self, *exc):
        self.restore()


def recover_backup():
    if not BACKUP.exists():
        return
    data = BACKUP.read_bytes()
    if data == b'\0absent':
        CONFIG.unlink(missing_ok=True)
    else:
        CONFIG.write_bytes(data)
    BACKUP.unlink()
    print('restored larik-rook config from a leftover bench backup', file=sys.stderr)


# ---------------------------------------------------------------- workspace

def sh(args, cwd, timeout=180, **kw):
    return subprocess.run(args, cwd=cwd, capture_output=True, text=True, timeout=timeout, **kw)


def prepare(task, root):
    wd = Path(tempfile.mkdtemp(prefix=f'{task}-', dir=root)).resolve()
    shutil.copytree(FIXTURE, wd, dirs_exist_ok=True)
    ov = OVERLAYS / task
    if ov.exists():
        shutil.copytree(ov, wd, dirs_exist_ok=True)
    env = dict(os.environ, GIT_AUTHOR_NAME='bench', GIT_AUTHOR_EMAIL='bench@localhost',
               GIT_COMMITTER_NAME='bench', GIT_COMMITTER_EMAIL='bench@localhost')
    for args in (['git', 'init', '-q'], ['git', 'add', '-A'], ['git', 'commit', '-qm', 'fixture']):
        r = sh(args, wd, env=env)
        if r.returncode:
            raise RuntimeError(f'{args}: {r.stderr}')
    return wd


# ---------------------------------------------------------------- runners

def timed(cmd, cwd, env=None):
    """Run cmd under /usr/bin/time -l; return wall, first-output offset, stdout, stderr, rc, peak RSS bytes."""
    launch_epoch_ms = time.time() * 1000
    t0 = time.monotonic()
    first = [None]
    p = subprocess.Popen(['/usr/bin/time', '-l', *cmd], cwd=cwd, stdin=subprocess.DEVNULL,
                         stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True, env=env)
    bufs = {'out': [], 'err': []}

    def pump(stream, key):
        for chunk in iter(lambda: stream.read1(4096), b''):
            if first[0] is None:
                first[0] = time.monotonic() - t0
            bufs[key].append(chunk)

    ths = [threading.Thread(target=pump, args=(p.stdout, 'out'), daemon=True),
           threading.Thread(target=pump, args=(p.stderr, 'err'), daemon=True)]
    for t in ths:
        t.start()
    timed_out = False
    try:
        p.wait(timeout=TIMEOUT_S)
    except subprocess.TimeoutExpired:
        timed_out = True
        os.killpg(p.pid, signal.SIGTERM)
        try:
            p.wait(timeout=15)
        except subprocess.TimeoutExpired:
            os.killpg(p.pid, signal.SIGKILL)
            p.wait()
    wall = time.monotonic() - t0
    for t in ths:
        t.join(timeout=5)
    out = b''.join(bufs['out']).decode(errors='replace')
    err = b''.join(bufs['err']).decode(errors='replace')
    m = re.search(r'(\d+)\s+maximum resident set size', err)
    rss = int(m.group(1)) if m else None
    m = re.search(r'(\d+)\s+peak memory footprint', err)
    foot = int(m.group(1)) if m else None
    # strip /usr/bin/time's own block from stderr
    err = re.split(r'(?:^|\n)\s+[\d.]+ real\s', err)[0]
    return dict(wall_s=wall, first_output_s=first[0], stdout=out, stderr=err, rc=p.returncode,
                timed_out=timed_out, peak_rss_bytes=rss, peak_footprint_bytes=foot, launch_epoch_ms=launch_epoch_ms)


def larik_session(wd):
    best = None
    for info in (LARIK_HOME / 'sessions').glob('*/info.json'):
        try:
            d = json.loads(info.read_text())
        except (OSError, ValueError):
            continue
        if Path(d.get('workdir', '')).resolve() == wd:
            if best is None or info.stat().st_mtime > best.stat().st_mtime:
                best = info
    return best.parent if best else None


def run_larik(task, wd, binary):
    r = timed([binary, '--provider', 'openai', '--model', MODEL, '-p', TASKS[task]['prompt']], wd)
    r['final_text'] = r['stdout']
    sd = larik_session(wd)
    r['session_dir'] = str(sd) if sd else None
    if sd:
        meta = _json(sd / 'meta.json') or {}
        r.update(input_tokens=meta.get('input_tokens'), cached_tokens=meta.get('cached_tokens'),
                 output_tokens=meta.get('output_tokens'), tool_calls=meta.get('bash_calls'),
                 subagent_requests=meta.get('subagent_requests'))
        tm = _json(sd / 'timings.json')
        if tm:
            ev = tm.get('events', [])
            r['model_requests'] = sum(1 for e in ev if e['phase'] == 'provider_attempt')
            ft = [e['start_ms'] + e['duration_ms'] for e in ev if e['phase'] == 'first_text']
            r['ttft_task_s'] = min(ft) / 1000 if ft else None
            r['task_wall_s'] = tm.get('wall_ms', 0) / 1000
            # launch-relative approximation: process overhead outside the task + task-relative first text
            if ft:
                r['ttft_s'] = r['wall_s'] - r['task_wall_s'] + r['ttft_task_s']
            r['phase_ms'] = {k: v['inclusive_ms'] for k, v in tm.get('totals', {}).items()}
            if not r.get('tool_calls'):
                r['tool_calls'] = sum(1 for e in ev if e['phase'] == 'tool')
    return r


OPENCODE_ENV = dict(os.environ, OPENCODE_DISABLE_CLAUDE_CODE='1', OPENCODE_DISABLE_AUTOUPDATE='1')


def run_opencode(task, wd, binary):
    r = timed([binary, 'run', '--standalone', '--model', f'openai/{MODEL}#{EFFORT}', '--format', 'json',
               '--auto', '--archived', '--title', f'bench-{task}', TASKS[task]['prompt']], wd, env=OPENCODE_ENV)
    r.update(parse_opencode(r['stdout'], r['launch_epoch_ms']))
    return r


def parse_opencode(stdout, launch_epoch_ms):
    """Tolerant parse of `opencode run --format json` JSON lines (schema learned from the dry run)."""
    texts, tools, steps, tok = [], 0, 0, dict(input=0, output=0, reasoning=0, cache_read=0)
    first_text_ts = None
    for line in stdout.splitlines():
        try:
            ev = json.loads(line)
        except ValueError:
            continue
        typ = str(ev.get('type', ''))
        ts = ev.get('timestamp')
        part = ev.get('part') if isinstance(ev.get('part'), dict) else ev
        ptype = str(part.get('type', typ))
        if ptype == 'text' and part.get('text'):
            texts.append(part['text'])
            if first_text_ts is None and isinstance(ts, (int, float)):
                first_text_ts = ts
        elif ptype in ('tool', 'tool_use', 'tool-call'):
            tools += 1
        elif ptype in ('step-finish', 'step_finish'):
            steps += 1
            t = part.get('tokens') or {}
            tok['input'] += t.get('input', 0) or 0
            tok['output'] += t.get('output', 0) or 0
            tok['reasoning'] += t.get('reasoning', 0) or 0
            tok['cache_read'] += (t.get('cache') or {}).get('read', 0) or 0
    ttft = (first_text_ts - launch_epoch_ms) / 1000 if first_text_ts else None
    return dict(final_text='\n'.join(texts), tool_calls=tools, model_requests=steps or None,
                input_tokens=tok['input'] or None, output_tokens=tok['output'] or None,
                reasoning_tokens=tok['reasoning'] or None, cached_tokens=tok['cache_read'] or None,
                ttft_s=ttft)


def _json(p):
    try:
        return json.loads(Path(p).read_text())
    except (OSError, ValueError):
        return None


# ---------------------------------------------------------------- checks

def go_test(wd):
    r = sh(['go', 'test', './...'], wd)
    return r.returncode == 0, r.stdout[-400:] + r.stderr[-400:]


def clean(wd):
    return sh(['git', 'diff', '--quiet', 'HEAD'], wd).returncode == 0


def inv(wd, *args):
    return sh(['go', 'run', './cmd/inv', *args], wd)


def check(task, wd, text):
    global BASE_OUTPUT
    if task == 't1':
        low = text.lower()
        ok = 'parsequantity' in low and 'negative' in low and ('10000' in text or '10,000' in text
                                                               or 'maxquantity' in low) and 'empty' in low
        return (ok and clean(wd)), f'answer_ok={ok} clean={clean(wd)}'
    if task == 't2':
        ok, log = go_test(wd)
        test_same = sh(['git', 'diff', '--quiet', 'HEAD', '--', 'internal/store/store_test.go'], wd).returncode == 0
        return ok and test_same, f'go_test={ok} test_untouched={test_same}'
    if task == 't3':
        ok, log = go_test(wd)
        two = inv(wd, '-limit', '2')
        allv = inv(wd)
        n2 = sum(1 for l in two.stdout.splitlines() if l.startswith('- '))
        na = sum(1 for l in allv.stdout.splitlines() if l.startswith('- '))
        summ = two.stdout.strip().endswith('most valuable gear') and '5 items' in two.stdout
        tests = sum(p.read_text().count('func Test') for p in wd.rglob('*_test.go'))
        res = ok and n2 == 2 and na == 5 and summ and tests > BASE_TESTS
        return res, f'go_test={ok} limit2_lines={n2} all_lines={na} summary_all={summ} tests={tests}'
    if task == 't4':
        ok, log = go_test(wd)
        left = [str(p.relative_to(wd)) for p in wd.rglob('*.go') if re.search(r'\bQty\b', p.read_text())]
        has = 'Quantity' in (wd / 'internal/model/model.go').read_text()
        if BASE_OUTPUT is None:
            BASE_OUTPUT = inv(FIXTURE).stdout
        same = inv(wd).stdout == BASE_OUTPUT
        return ok and not left and has and same, f'go_test={ok} qty_left={left} quantity={has} output_same={same}'
    if task == 't5':
        shutil.copy(HIDDEN / 't5' / 'report_hidden_test.go', wd / 'internal/report/')
        ok, log = go_test(wd)
        e = inv(wd, '-file', 'testdata/empty.csv')
        no_panic = e.returncode == 0 and e.stdout.strip().startswith('0 items')
        return ok and no_panic, f'go_test_with_hidden={ok} empty_ok={no_panic}'
    if task == 't6':
        low = text.lower()
        missing = [p for p in ('model', 'parse', 'store', 'report', 'format', 'cmd/inv') if p not in low]
        return (not missing and clean(wd)), f'missing={missing} clean={clean(wd)}'
    raise KeyError(task)


# ---------------------------------------------------------------- startup

def startup(larik, opencode, n=10):
    out = {}
    for name, cmd in (('larik-rook', [larik, '--help']), ('opencode', [opencode, '--version'])):
        ts = []
        for _ in range(n):
            t0 = time.monotonic()
            subprocess.run(cmd, capture_output=True)
            ts.append(time.monotonic() - t0)
        out[name] = dict(median_s=statistics.median(ts), min_s=min(ts), max_s=max(ts))
    return out


# ---------------------------------------------------------------- main

def cmd_run(a):
    larik = str(Path(a.larik).resolve())
    opencode = shutil.which(a.opencode) or a.opencode
    tasks = a.tasks.split(',')
    stamp = time.strftime('%Y%m%d-%H%M%S')
    outdir = Path(a.out or HERE / 'results' / stamp)
    (outdir / 'raw').mkdir(parents=True, exist_ok=True)
    workroot = Path(tempfile.mkdtemp(prefix='larik-bench-'))
    meta = dict(model=MODEL, effort=EFFORT, opencode_env='OPENCODE_DISABLE_CLAUDE_CODE=1 OPENCODE_DISABLE_AUTOUPDATE=1', tasks=tasks, reps=a.reps, cooldown_s=a.cooldown,
                timeout_s=TIMEOUT_S, larik=larik, opencode=opencode,
                opencode_version=sh([opencode, '--version'], HERE).stdout.strip(),
                larik_commit=sh(['git', 'rev-parse', '--short', 'HEAD'], REPO).stdout.strip(),
                workroot=str(workroot), started=stamp)
    meta['startup'] = startup(larik, opencode)
    (outdir / 'meta.json').write_text(json.dumps(meta, indent=2))
    if a.mode == 'status-ab':
        arms = {'larik-status-on': dict(status_line=True), 'larik-status-off': dict(status_line=False)}
        runners = {k: (lambda t, w: run_larik(t, w, larik)) for k in arms}
    else:
        arms = {'larik-rook': {}, 'opencode': {}}
        runners = {'larik-rook': lambda t, w: run_larik(t, w, larik),
                   'opencode': lambda t, w: run_opencode(t, w, opencode)}
    names = list(arms)
    meta['mode'], meta['arms'] = a.mode, arms
    (outdir / 'meta.json').write_text(json.dumps(meta, indent=2))
    first = True
    with ConfigSwap() as swap, open(outdir / 'runs.jsonl', 'a') as f:
        for rep in range(a.reps):
            for i, task in enumerate(tasks):
                order = names if (rep + i) % 2 == 0 else names[::-1]
                for tool in order:
                    if not first and a.cooldown:
                        time.sleep(a.cooldown)
                    first = False
                    swap.set(**arms[tool])
                    wd = prepare(task, workroot)
                    print(f'[rep {rep + 1}/{a.reps}] {task} {tool} ...', file=sys.stderr, flush=True)
                    r = runners[tool](task, wd)
                    passed, why = check(task, wd, r.get('final_text', '')) if not r['timed_out'] else (False, 'timeout')
                    tag = f'{task}-{tool}-r{rep + 1}'
                    (outdir / 'raw' / f'{tag}.stdout').write_text(r.pop('stdout'))
                    (outdir / 'raw' / f'{tag}.stderr').write_text(r.pop('stderr'))
                    (outdir / 'raw' / f'{tag}.diff').write_text(sh(['git', 'diff', 'HEAD'], wd).stdout)
                    r.pop('final_text', None)
                    rec = dict(task=task, tool=tool, rep=rep + 1, workdir=str(wd), passed=passed, check=why, **r)
                    f.write(json.dumps(rec) + '\n')
                    f.flush()
                    print(f'    {"PASS" if passed else "FAIL"} {r["wall_s"]:.1f}s  {why}', file=sys.stderr, flush=True)
    print(outdir)
    cmd_summarize(argparse.Namespace(dir=str(outdir)))


def fmt(v, d=1):
    return '–' if v is None else f'{v:.{d}f}'


def stats(vals):
    vals = [v for v in vals if v is not None]
    if not vals:
        return None, None, None
    return statistics.median(vals), min(vals), max(vals)


def cmd_summarize(a):
    d = Path(a.dir)
    runs = [json.loads(l) for l in (d / 'runs.jsonl').read_text().splitlines() if l.strip()]
    meta = _json(d / 'meta.json') or {}
    tools = list(meta.get('arms') or ('larik-rook', 'opencode'))
    rows = ['| Task | Tool | Pass | Wall s (med / min / max) | TTFT s | Model reqs | Tool calls | In tok | Out tok | Peak RSS MB | Footprint MB |',
            '| --- | --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |']
    summary = {}
    for task in meta.get('tasks') or sorted({r['task'] for r in runs}):
        for tool in tools:
            rs = [r for r in runs if r['task'] == task and r['tool'] == tool]
            if not rs:
                continue
            med, lo, hi = stats([r['wall_s'] for r in rs])
            g = lambda k: stats([r.get(k) for r in rs])[0]
            ttft = g('ttft_s')
            rss = g('peak_rss_bytes')
            foot = g('peak_footprint_bytes')
            p = sum(r['passed'] for r in rs)
            summary[f'{task}/{tool}'] = dict(pass_=p, n=len(rs), wall_med=med, wall_min=lo, wall_max=hi,
                                             first_output=g('first_output_s'), ttft=ttft,
                                             model_requests=g('model_requests'), tool_calls=g('tool_calls'),
                                             input_tokens=g('input_tokens'), output_tokens=g('output_tokens'),
                                             peak_rss_mb=rss / 1e6 if rss else None,
                                             footprint_mb=foot / 1e6 if foot else None)
            s = summary[f'{task}/{tool}']
            rows.append(f'| {task} {TASKS[task]["kind"]} | {tool} | {p}/{len(rs)} | {fmt(med)} / {fmt(lo)} / {fmt(hi)} | '
                        f'{fmt(ttft)} | {fmt(s["model_requests"], 0)} | {fmt(s["tool_calls"], 0)} | '
                        f'{fmt(s["input_tokens"], 0)} | {fmt(s["output_tokens"], 0)} | {fmt(s["peak_rss_mb"], 0)} | {fmt(s["footprint_mb"], 0)} |')
    for tool in tools:
        rs = [r for r in runs if r['tool'] == tool]
        if rs:
            med, lo, hi = stats([r['wall_s'] for r in rs])
            rows.append(f'| **all** | {tool} | {sum(r["passed"] for r in rs)}/{len(rs)} | {fmt(med)} / {fmt(lo)} / {fmt(hi)} | | | | | | | |')
    table = '\n'.join(rows)
    (d / 'summary.md').write_text(table + '\n')
    (d / 'summary.json').write_text(json.dumps(dict(meta=meta, per_cell=summary), indent=2))
    print(table)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest='cmd', required=True)
    r = sub.add_parser('run')
    r.add_argument('--tasks', default=','.join(TASKS))
    r.add_argument('--reps', type=int, default=3)
    r.add_argument('--cooldown', type=int, default=30)
    r.add_argument('--larik', default=str(REPO / 'bin' / 'larik-rook'))
    r.add_argument('--opencode', default='opencode')
    r.add_argument('--out')
    r.add_argument('--mode', choices=['compare', 'status-ab'], default='compare',
                   help='compare: larik-rook vs opencode; status-ab: larik-rook with status_line on vs off')
    s = sub.add_parser('summarize')
    s.add_argument('dir')
    sub.add_parser('selftest', help='check each task check fails on the fixture and passes on reference solutions')
    a = ap.parse_args()
    if a.cmd == 'run':
        cmd_run(a)
    elif a.cmd == 'summarize':
        cmd_summarize(a)
    else:
        cmd_selftest()


# ---------------------------------------------------------------- self-test

REF_ANSWER_T1 = ('ParseQuantity trims spaces and parses an integer; it rejects empty input, non-integers, '
                 'negative numbers and values above MaxQuantity (10000).')
REF_ANSWER_T6 = 'Packages: cmd/inv (CLI), internal/model, internal/parse, internal/store, internal/report, internal/format.'


def reference(task, wd):
    """Apply a hand-made correct solution."""
    if task == 't2':
        p = wd / 'internal/store/store.go'
        p.write_text(p.read_text().replace('(100 - percent) / 10\n', '(100 - percent) / 100\n'))
    elif task == 't3':
        m = wd / 'cmd/inv/main.go'
        s = m.read_text()
        s = s.replace('\tflag.Parse()\n\tif err := run(*file, *discount); err != nil {',
                      '\tlimit := flag.Int("limit", 0, "print at most N items (0 = all)")\n\tflag.Parse()\n'
                      '\tif err := run(*file, *discount, *limit); err != nil {')
        s = s.replace('func run(path string, discount int) error {', 'func run(path string, discount, limit int) error {')
        s = s.replace('\treport.List(os.Stdout, s.Items())', '\treport.List(os.Stdout, report.Limit(s.Items(), limit))')
        m.write_text(s)
        r = wd / 'internal/report/report.go'
        r.write_text(r.read_text() + '\n// Limit returns at most n items; n <= 0 returns all.\n'
                     'func Limit(items []model.Item, n int) []model.Item {\n\tif n <= 0 || n >= len(items) {\n'
                     '\t\treturn items\n\t}\n\treturn items[:n]\n}\n')
        (wd / 'internal/report/limit_test.go').write_text(
            'package report\n\nimport (\n\t"testing"\n\n\t"invtool/internal/model"\n)\n\n'
            'func TestLimit(t *testing.T) {\n\tit := []model.Item{{Name: "a"}, {Name: "b"}, {Name: "c"}}\n'
            '\tif len(Limit(it, 2)) != 2 || len(Limit(it, 0)) != 3 {\n\t\tt.Fatal("limit")\n\t}\n}\n')
    elif task == 't4':
        for p in wd.rglob('*.go'):
            p.write_text(re.sub(r'\bQty\b', 'Quantity', p.read_text()))
    elif task == 't5':
        p = wd / 'internal/report/report.go'
        p.write_text(p.read_text().replace('\ttop, total := items[0], 0',
                                           '\tif len(items) == 0 {\n\t\treturn "0 items"\n\t}\n\ttop, total := items[0], 0'))


def cmd_selftest():
    root = Path(tempfile.mkdtemp(prefix='larik-bench-selftest-'))
    bad = 0
    for task in TASKS:
        wd = prepare(task, root)
        neg_text = '' if task in ('t1', 't6') else 'done'
        neg, why_n = check(task, wd, neg_text)
        wd2 = prepare(task, root)
        reference(task, wd2)
        text = REF_ANSWER_T1 if task == 't1' else REF_ANSWER_T6 if task == 't6' else 'done'
        pos, why_p = check(task, wd2, text)
        ok = (not neg) and pos
        bad += not ok
        print(f'{task}: {"OK " if ok else "BAD"} untouched={neg} ({why_n}) | reference={pos} ({why_p})')
    shutil.rmtree(root, ignore_errors=True)
    sys.exit(1 if bad else 0)


if __name__ == '__main__':
    main()
