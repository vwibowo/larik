#!/usr/bin/env python3
"""Credential-free, loopback-only CLI diagnostics integration tests.

Build first: go build -o bin/larik-rook ./cmd/larik-rook
Run: python3 scripts/test-diagnostics.py --binary ./bin/larik-rook
Uses only Python's standard library. Artifacts are synthetic, not real-provider
latency measurements. It never loads the person's application config/auth files.
"""
import argparse
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PROMPT = 'synthetic-prompt-sentinel: complete the local diagnostic fixture'
ANSWER = 'synthetic-answer-sentinel: diagnostic complete'
TOOL_OUTPUT = 'synthetic-tool-output-sentinel'


def require(condition, message):
    if not condition:
        raise AssertionError(message)


class State:
    def __init__(self, scenario):
        self.scenario = scenario
        self.requests = []
        self.requested = threading.Event()
        self.stop = threading.Event()
        self.errors = []
        self.lock = threading.Lock()
        self.parents = 0
        self.active_workers = 0
        self.max_active_workers = 0
        self.worker_barrier = threading.Barrier(2)
        self.workers_waiting = threading.Event()


class FixtureHandler(BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'

    def log_message(self, *_):
        pass

    def do_POST(self):
        state = self.server.state
        try:
            expected_path = '/v1/messages' if state.scenario.startswith('anthropic-') else '/v1/responses' if state.scenario.startswith('responses-') else '/v1/chat/completions'
            require(self.path == expected_path, 'unexpected request path')
            require(not self.headers.get('Authorization'), 'fixture received auth header')
            require(not self.headers.get('X-Api-Key'), 'fixture received API key header')
            body = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
            state.requests.append(body)
            state.requested.set()
            count = len(state.requests)
            scenario = state.scenario
            if scenario in ('retry-once', 'retry-exhausted', 'retry-budget'):
                if scenario != 'retry-once' or count == 1:
                    payload = json.dumps({'error': {'code': 'server_error', 'message': 'synthetic temporary failure'}}).encode()
                    self.send_response(503)
                    self.send_header('Content-Type', 'application/json')
                    self.send_header('Content-Length', str(len(payload)))
                    if scenario == 'retry-budget':
                        self.send_header('Retry-After', '5')
                    self.end_headers()
                    self.wfile.write(payload)
                    self.wfile.flush()
                    return
            self.send_response(200)
            self.send_header('Content-Type', 'text/event-stream')
            self.send_header('Connection', 'close')
            if scenario == 'partial-disconnect':
                self.send_header('Transfer-Encoding', 'chunked')
            self.end_headers()
            self.wfile.flush()
            self.close_connection = True
            if scenario.startswith('subagents-'):
                self.subagent_response(body, state)
                return
            if scenario in ('request-deadline', 'idle-deadline', 'task-deadline', 'interrupt'):
                state.stop.wait(8)
                return
            if scenario == 'heartbeat':
                for _ in range(14):
                    self.wfile.write(b': synthetic heartbeat\n\n')
                    self.wfile.flush()
                    if state.stop.wait(.1):
                        return
            if scenario.startswith('anthropic-'):
                self.write_named_event('message_start', {'type': 'message_start', 'message': {'id': 'fixture', 'type': 'message', 'role': 'assistant', 'model': 'synthetic-fixture-model', 'content': [], 'usage': {'input_tokens': 12, 'output_tokens': 0}}})
                self.write_named_event('content_block_start', {'type': 'content_block_start', 'index': 0, 'content_block': {'type': 'text', 'text': ''}})
                self.write_named_event('content_block_delta', {'type': 'content_block_delta', 'index': 0, 'delta': {'type': 'text_delta', 'text': ANSWER}})
                if scenario == 'anthropic-success':
                    self.write_named_event('content_block_stop', {'type': 'content_block_stop', 'index': 0})
                    self.write_named_event('message_delta', {'type': 'message_delta', 'delta': {'stop_reason': 'end_turn'}, 'usage': {'output_tokens': 8}})
                    self.write_named_event('message_stop', {'type': 'message_stop'})
                return
            if scenario.startswith('responses-'):
                self.write_named_event('response.output_text.delta', {'type': 'response.output_text.delta', 'delta': ANSWER})
                if scenario == 'responses-success':
                    self.write_named_event('response.completed', {'type': 'response.completed', 'response': {'id': 'fixture', 'status': 'completed', 'output': [{'type': 'message', 'role': 'assistant', 'content': [{'type': 'output_text', 'text': ANSWER}]}], 'usage': {'input_tokens': 12, 'output_tokens': 8}}})
                return
            if scenario in ('partial-disconnect', 'premature-clean-close'):
                data = self.event({'choices': [{'delta': {'content': 'synthetic partial response'}}]})
                if scenario == 'partial-disconnect':
                    self.wfile.write(('%x\r\n' % len(data)).encode() + data + b'\r\n')
                    self.wfile.flush()
                    self.connection.shutdown(socket.SHUT_RDWR)
                    self.connection.close()
                else:
                    self.wfile.write(data)
                    self.wfile.flush()
                return
            if scenario == 'tool-roundtrip' and count == 1:
                arguments = json.dumps({'command': "printf '%s\\n' '" + TOOL_OUTPUT + "'", 'description': 'Print synthetic integration test fixture output', 'timeout_s': 2})
                self.write_event({'choices': [{'delta': {'tool_calls': [{'index': 0, 'id': 'fixture-tool-1', 'type': 'function', 'function': {'name': 'bash', 'arguments': arguments}}]}, 'finish_reason': 'tool_calls'}], 'usage': {'prompt_tokens': 12, 'completion_tokens': 8}})
            else:
                if scenario == 'tool-roundtrip':
                    require(any(m.get('role') == 'tool' and TOOL_OUTPUT in m.get('content', '') for m in body['messages']), 'tool result was not sent back to provider')
                self.write_event({'choices': [{'delta': {'content': ANSWER}, 'finish_reason': 'stop'}], 'usage': {'prompt_tokens': 20, 'completion_tokens': 8}})
            self.wfile.write(b'data: [DONE]\n\n')
            self.wfile.flush()
        except (BrokenPipeError, ConnectionResetError):
            pass
        except Exception as exc:
            state.errors.append(type(exc).__name__ + ': ' + str(exc))
            self.close_connection = True

    def subagent_response(self, body, state):
        names = {tool.get('function', {}).get('name') for tool in body.get('tools', [])}
        worker_prompt = next((m.get('content', '') for m in body.get('messages', []) if m.get('role') == 'system'), '')
        worker = isinstance(worker_prompt, str) and worker_prompt.startswith('You are a read-only analysis worker, not the main agent.')
        if worker:
            require(not {'bash', 'subagents', 'mcp'} & names, 'worker received unsafe tools')
            first_call = not any(m.get('role') == 'tool' for m in body['messages'])
            if first_call:
                require(names == {'read_file', 'list_files', 'search_files'}, 'inspection capabilities changed')
                require('call 1 of ' in worker_prompt, 'initial worker call budget missing')
                with state.lock:
                    state.active_workers += 1
                    state.max_active_workers = max(state.max_active_workers, state.active_workers)
                    if state.active_workers == 2:
                        state.workers_waiting.set()
                try:
                    state.worker_barrier.wait(timeout=3)
                    if state.scenario == 'subagents-cancel':
                        state.stop.wait(8)
                        return
                    if state.scenario == 'subagents-tool-denied':
                        name, arguments = 'bash', {'command': 'touch forbidden.txt'}
                    else:
                        name, arguments = 'read_file', {'path': 'fixture.txt'}
                    self.write_event({'choices': [{'delta': {'tool_calls': [{'index': 0, 'id': 'worker-file-call', 'type': 'function', 'function': {'name': name, 'arguments': json.dumps(arguments)}}]}, 'finish_reason': 'tool_calls'}], 'usage': {'prompt_tokens': 12, 'completion_tokens': 8}})
                finally:
                    with state.lock:
                        state.active_workers -= 1
            else:
                results = [m.get('content', '') for m in body['messages'] if m.get('role') == 'tool']
                expected = 'not permitted' if state.scenario == 'subagents-tool-denied' else 'Read-only synthetic workspace.'
                require(any(expected in result for result in results), 'worker file capability returned unexpected data')
                if state.scenario in ('subagents-budget-summary', 'subagents-budget-stop'):
                    require(not names and 'FINAL CALL' in worker_prompt and 'call 2 of 2' in worker_prompt, 'reserved final request still offered tools or lacked its budget')
                if state.scenario == 'subagents-budget-stop':
                    self.write_event({'choices': [{'delta': {'content': 'worker-partial-sentinel: fixture.txt was inspected; coverage is incomplete.', 'tool_calls': [{'index': 0, 'id': 'forbidden-final-call', 'type': 'function', 'function': {'name': 'bash', 'arguments': json.dumps({'command': 'touch forbidden.txt'})}}]}, 'finish_reason': 'tool_calls'}], 'usage': {'prompt_tokens': 20, 'completion_tokens': 8}})
                else:
                    self.write_event({'choices': [{'delta': {'content': ANSWER}, 'finish_reason': 'stop'}], 'usage': {'prompt_tokens': 20, 'completion_tokens': 8}})
        else:
            with state.lock:
                state.parents += 1
                parent_call = state.parents
            if state.scenario == 'subagents-disabled':
                require('subagents' not in names, 'opt-in worker tool enabled by default')
            else:
                require('subagents' in names, 'enabled worker tool was not offered')
            if parent_call == 1:
                arguments = {'tasks': [{'name': 'alpha', 'prompt': 'worker-alpha-sentinel: inspect fixture.txt'}, {'name': 'beta', 'prompt': 'worker-beta-sentinel: inspect fixture.txt'}]}
                self.write_event({'choices': [{'delta': {'tool_calls': [{'index': 0, 'id': 'coordinator-batch', 'type': 'function', 'function': {'name': 'subagents', 'arguments': json.dumps(arguments)}}]}, 'finish_reason': 'tool_calls'}], 'usage': {'prompt_tokens': 12, 'completion_tokens': 8}})
            else:
                results = [m.get('content', '') for m in body['messages'] if m.get('role') == 'tool']
                require(results, 'coordinator did not receive the batch result')
                if state.scenario == 'subagents-disabled':
                    require('Off' in results[-1], 'disabled worker call did not fail closed')
                else:
                    result = json.loads(results[-1])
                    require([w['name'] for w in result['workers']] == ['alpha', 'beta'], 'worker results reordered')
                    if state.scenario == 'subagents-budget-stop':
                        require(all(w['status'] == 'step_limit' for w in result['workers']), 'failed final worker falsely marked successful')
                        require(all('Unverified partial' in w.get('partial_output', '') and 'worker-partial-sentinel' in w['partial_output'] for w in result['workers']), 'labeled partial output was lost')
                    else:
                        require(all(w['status'] == 'ok' for w in result['workers']), 'worker did not finish')
                        require(all('partial_output' not in w for w in result['workers']), 'successful findings marked partial')
                    require(result['model_calls'] == 4, 'worker usage not aggregated')
                self.write_event({'choices': [{'delta': {'content': ANSWER}, 'finish_reason': 'stop'}], 'usage': {'prompt_tokens': 20, 'completion_tokens': 8}})
        self.wfile.write(b'data: [DONE]\n\n')
        self.wfile.flush()

    @staticmethod
    def event(data):
        return ('data: ' + json.dumps(data) + '\n\n').encode()

    def write_named_event(self, kind, data):
        self.wfile.write(('event: ' + kind + '\n').encode() + self.event(data))
        self.wfile.flush()

    def write_event(self, data):
        self.wfile.write(self.event(data))
        self.wfile.flush()


def run_case(binary, root, scenario, overrides=None, success=True, requests=1, reason=None, outcome=None):
    folder = root / scenario
    home, work, user_home, tmp = [folder / name for name in ('state', 'workspace', 'user-home', 'tmp')]
    for path in (home, work, user_home, tmp):
        path.mkdir(parents=True)
    (work / 'fixture.txt').write_text('Read-only synthetic workspace.\n')
    # A minimal environment avoids personal shell startup, SDK credential/default
    # header variables, Git configuration and any real application state.
    env = {'PATH': '/usr/bin:/bin:/usr/sbin:/sbin', 'HOME': str(user_home), 'TMPDIR': str(tmp), 'TERM': 'dumb', 'LC_ALL': 'C', 'LARIK_ROOK_HOME': str(home)}
    subprocess.run(['git', 'init', '-q', str(work)], env=env, check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    original_head = (work / '.git' / 'HEAD').read_bytes()
    state = State(scenario)
    server = ThreadingHTTPServer(('127.0.0.1', 0), FixtureHandler)
    server.daemon_threads = True
    server.state = state
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    config = {'provider': 'openai', 'model': 'synthetic-fixture-model', 'api_type': 'completions', 'api_base': 'http://127.0.0.1:%d/v1' % server.server_port, 'auth': 'none', 'workdir': str(work), 'debug_timings': True, 'max_turns': 4, 'request_max_retries': 2, 'connection_max_retries': 2, 'request_timeout_s': 4, 'stream_idle_timeout_s': 2, 'retry_timeout_s': 3, 'task_timeout_s': 6, 'snapshot_timeout_s': 3, 'tool_output_max_chars': 4000, 'bash_timeout_s': 2}
    if scenario.startswith('anthropic-'):
        config['api_type'] = 'messages'
        config['api_base'] = 'http://127.0.0.1:%d' % server.server_port
    elif scenario.startswith('responses-'):
        config['api_type'] = 'responses'
    if scenario.startswith('subagents-') and scenario != 'subagents-disabled':
        config['subagents'] = {'enabled': True, 'max_parallel': 2, 'max_tasks': 4, 'max_turns': 3, 'timeout_s': 4}
        if scenario in ('subagents-budget-summary', 'subagents-budget-stop'):
            config['subagents']['max_turns'] = 2
    config.update(overrides or {})
    config_path = home / 'config.json'
    config_path.write_text(json.dumps(config))
    config_path.chmod(0o600)
    started = time.monotonic()
    process = None
    try:
        process = subprocess.Popen([str(binary), '-p', PROMPT], env=env, cwd=str(work), stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True)
        if scenario in ('interrupt', 'subagents-cancel'):
            ready = state.workers_waiting if scenario == 'subagents-cancel' else state.requested
            require(ready.wait(4), 'application did not reach the expected mock requests')
            process.send_signal(signal.SIGINT)
        stdout, stderr = process.communicate(timeout=12)
        if scenario == 'subagents-cancel':
            # Mock HTTP handlers wait on the fixture signal, not the client's Go
            # context. Release/join them before checking fixture concurrency.
            state.stop.set()
            until = time.monotonic() + 1
            while state.active_workers and time.monotonic() < until:
                time.sleep(.01)
        elapsed = time.monotonic() - started
        (folder / 'stdout.txt').write_bytes(stdout)
        (folder / 'stderr.txt').write_bytes(stderr)
        require(process.returncode != 66 and b'WARNING: DATA RACE' not in stderr, 'race detector reported a concurrent access')
        require(not state.errors, 'mock-provider assertion: ' + '; '.join(state.errors))
        require((process.returncode == 0) == success, 'unexpected CLI exit %s: %s' % (process.returncode, stderr.decode(errors='replace')))
        require(len(state.requests) == requests, 'expected %d request(s), received %d' % (requests, len(state.requests)))
        if success:
            require(stdout.decode().strip() == ANSWER, 'final answer mismatch')
        else:
            require(not stdout.strip(), 'failed task printed a successful final answer')
            if reason:
                require(reason in stderr.decode(errors='replace'), 'missing expected stop reason: ' + reason)
        reports = list((home / 'sessions').glob('*/timings.json'))
        report = None
        if config['debug_timings'] and scenario != 'invalid-budget':
            require(len(reports) == 1, 'expected one task timing report')
            report_path = reports[0]
            raw = report_path.read_text()
            report = json.loads(raw)
            require(report_path.stat().st_mode & 0o777 == 0o600, 'timing report is not private')
            for sentinel in (PROMPT, ANSWER, TOOL_OUTPUT, 'synthetic partial response', 'worker-alpha-sentinel', 'worker-beta-sentinel', 'worker-partial-sentinel'):
                require(sentinel not in raw, 'timing report contains a payload sentinel')
            require(len(report['events']) <= 512 and report['wall_ms'] > 0, 'invalid timing report bounds')
            task_events = [event for event in report['events'] if event['phase'] == 'task']
            require(len(task_events) == 1, 'missing task outcome')
            if outcome:
                require(task_events[0]['outcome'] == outcome, 'wrong task outcome')
            if scenario.startswith('subagents-'):
                metadata = json.loads((report_path.parent / 'meta.json').read_text())
                require(metadata['bash_calls'] == 0 and not (work / 'forbidden.txt').exists(), 'worker obtained shell/write capability')
                if scenario != 'subagents-disabled':
                    require(state.max_active_workers == 2 and state.active_workers == 0, 'workers failed to overlap or join')
                    require(metadata['subagent_calls'] == 2, 'parent worker count missing')
                    require(report['totals']['subagent_batch']['count'] == 1, 'batch timing missing')
                    worker_ids = {event.get('worker') for event in report['events'] if event['phase'] == 'provider_attempt' and event.get('worker')}
                    require(worker_ids == {1, 2}, 'timings lost worker identities')
                    if scenario != 'subagents-cancel':
                        require(metadata['subagent_requests'] == 4 and metadata['input_tokens'] == 96 and metadata['output_tokens'] == 48, 'worker usage accounting changed')
                        require(report['totals']['subagent_file']['count'] == 2, 'unexpected extra file dispatch (possibly on final call)')
            if scenario == 'tool-roundtrip':
                require(report['totals']['provider_attempt']['count'] == 2, 'missing model-step attribution')
                require(report['totals']['tool']['count'] == 1, 'missing tool attribution')
                require('snapshot_finish' in report['totals'], 'undo finalization was not measured')
                entries = json.loads((report_path.parent / 'snapshots.json').read_text())
                require(entries[-1].get('end'), 'successful task did not finalize its undo record')
            if scenario == 'heartbeat':
                first_event = next(event['duration_ms'] for event in report['events'] if event['phase'] == 'first_event')
                first_byte = next(event['duration_ms'] for event in report['events'] if event['phase'] == 'first_byte')
                require(first_event >= 1000 and first_byte < first_event, 'heartbeat liveness confused with parsed model progress')
            if scenario == 'retry-once':
                require(report['totals']['provider_attempt']['count'] == 2 and report['totals']['retry_wait']['count'] == 1, 'retry attribution missing')
        else:
            require(not reports, 'unexpected timing report')
        require((work / 'fixture.txt').read_text() == 'Read-only synthetic workspace.\n', 'workspace contents changed')
        require((work / '.git' / 'HEAD').read_bytes() == original_head and not (work / '.git' / 'index').exists(), 'application modified the project Git state')
        return {'scenario': scenario, 'status': 'PASS', 'elapsed_s': round(elapsed, 3), 'exit_code': process.returncode, 'requests': len(state.requests), 'timing_report': str(reports[0].relative_to(root)) if reports else None, 'wall_ms': report['wall_ms'] if report else None, 'phase_totals': report['totals'] if report else {}, 'max_parallel_workers': state.max_active_workers}
    finally:
        state.stop.set()
        if process is not None and process.poll() is None:
            os.killpg(process.pid, signal.SIGKILL)
            process.communicate()
        server.shutdown()
        server.server_close()
        thread.join(timeout=2)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, default=Path('bin/larik-rook'))
    parser.add_argument('--artifacts', type=Path)
    parser.add_argument('--scenarios', help='optional comma-separated scenario names')
    args = parser.parse_args()
    binary = args.binary.resolve()
    require(binary.is_file(), 'build the binary first: go build -o bin/larik-rook ./cmd/larik-rook')
    root = args.artifacts.resolve() if args.artifacts else Path(tempfile.mkdtemp(prefix='rook-diagnostics-e2e-'))
    root.mkdir(parents=True, exist_ok=True)
    cases = [
        ('success', {}, True, 1, None, 'ok'),
        ('tool-roundtrip', {}, True, 2, None, 'ok'),
        ('retry-once', {}, True, 2, None, 'ok'),
        ('retry-exhausted', {}, False, 3, 'HTTP 503', 'error'),
        ('retry-budget', {'retry_timeout_s': 1}, False, 1, 'retry elapsed budget', 'deadline'),
        ('heartbeat', {'stream_idle_timeout_s': 1}, True, 1, None, 'ok'),
        ('idle-deadline', {'stream_idle_timeout_s': 1, 'request_timeout_s': 4}, False, 1, 'stream_idle_timeout_s', 'deadline'),
        ('request-deadline', {'stream_idle_timeout_s': 0, 'request_timeout_s': 1}, False, 1, 'request_timeout_s', 'deadline'),
        ('task-deadline', {'stream_idle_timeout_s': 0, 'request_timeout_s': 4, 'task_timeout_s': 1}, False, 1, 'task deadline', 'deadline'),
        ('partial-disconnect', {}, False, 1, 'partial response', 'error'),
        ('premature-clean-close', {}, False, 1, 'partial response', 'error'),
        ('interrupt', {}, False, 1, 'context canceled', 'cancelled'),
        ('diagnostics-off', {'debug_timings': False}, True, 1, None, None),
        ('anthropic-success', {}, True, 1, None, 'ok'),
        ('anthropic-premature-close', {}, False, 1, 'partial response', 'error'),
        ('responses-success', {}, True, 1, None, 'ok'),
        ('responses-premature-close', {}, False, 1, 'partial response', 'error'),
        ('subagents-parallel', {}, True, 6, None, 'ok'),
        ('subagents-budget-summary', {}, True, 6, None, 'ok'),
        ('subagents-budget-stop', {}, True, 6, None, 'ok'),
        ('subagents-tool-denied', {}, True, 6, None, 'ok'),
        ('subagents-cancel', {}, False, 3, 'context canceled', 'cancelled'),
        ('subagents-disabled', {}, True, 2, None, 'ok'),
        ('invalid-budget', {'task_timeout_s': -1}, False, 0, 'task_timeout_s', None),
    ]
    if args.scenarios:
        selected = set(args.scenarios.split(','))
        require(selected <= {case[0] for case in cases}, 'unknown scenario selection')
        cases = [case for case in cases if case[0] in selected]
    results = []
    for scenario, overrides, success, requests, reason, outcome in cases:
        try:
            result = run_case(binary, root, scenario, overrides, success, requests, reason, outcome)
        except Exception as exc:
            result = {'scenario': scenario, 'status': 'FAIL', 'error': str(exc)}
        results.append(result)
        print('%s %s%s' % (result['status'], scenario, ': ' + result['error'] if 'error' in result else ' (%.3fs)' % result['elapsed_s']), flush=True)
    summary = {'kind': 'synthetic-loopback-cli-integration', 'live_provider_latency': False, 'binary': str(binary), 'results': results}
    (root / 'summary.json').write_text(json.dumps(summary, indent=2) + '\n')
    print('Artifacts:', root)
    return 1 if any(item['status'] != 'PASS' for item in results) else 0


if __name__ == '__main__':
    raise SystemExit(main())
