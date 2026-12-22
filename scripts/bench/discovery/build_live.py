#!/usr/bin/env python3
"""Build a benchmark-only Agent extension via Go overlay; never edit production files."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile

root = Path(__file__).resolve().parents[3]
with tempfile.TemporaryDirectory(prefix='rook-live-overlay-') as td:
    overlays = {}
    edits = {
        'internal/agent/agent.go': [
            ('type Agent struct {', 'type Agent struct {\n BenchmarkTools []provider.Tool\n BenchmarkRun func(context.Context, provider.Call) (string, bool)\n'),
            ('func (a *Agent) runCall(ctx context.Context, k int, c provider.Call) string {', 'func (a *Agent) runCall(ctx context.Context, k int, c provider.Call) string {\n if !a.planning() && a.BenchmarkRun != nil {if out, ok := a.BenchmarkRun(ctx,c); ok {return out}}'),
        ],
        'internal/agent/subagents.go': [
            ('tools := []provider.Tool{a.tool}', 'tools := append([]provider.Tool{a.tool}, a.BenchmarkTools...)'),
        ],
    }
    for rel, replacements in edits.items():
        src = (root / rel).read_text()
        for old, new in replacements:
            if src.count(old) != 1:
                raise RuntimeError(f'Overlay anchor is not unique: {rel}: {old}')
            src = src.replace(old, new, 1)
        dst = Path(td) / Path(rel).name
        dst.write_text(src)
        overlays[str(root / rel)] = str(dst)
    overlay = Path(td) / 'overlay.json'
    overlay.write_text(json.dumps({'Replace': overlays}))
    subprocess.run(['go', 'build', '-overlay', str(overlay), '-o', sys.argv[1] if len(sys.argv)>1 else '/tmp/rook-live-bench', './scripts/bench/discovery'], cwd=root, check=True)
