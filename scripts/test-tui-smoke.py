#!/usr/bin/env python3
"""Exercise the real Bubble Tea program in a PTY with a synthetic provider.

Requires Go and pyte (install in a disposable venv: python3 -m pip install pyte).
Run: python3 scripts/test-tui-smoke.py --artifacts /tmp/rook-tui-smoke
No application config, credentials, model API, or real tool commands are used.
Artifacts contain synthetic screen snapshots and a raw terminal trace.
"""
import argparse
import base64
import codecs
import fcntl
import json
import os
from pathlib import Path
import pty
import re
import select
import signal
import struct
import subprocess
import tempfile
import termios
import time

try:
    import pyte
except ImportError:
    raise SystemExit("Install pyte in a disposable venv first (python3 -m pip install pyte).")

ROOT = Path(__file__).resolve().parent.parent


class Screen(pyte.Screen):
    """Support renderer commands absent from pyte 0.8.x, without changing it."""
    def tab(self):
        super().tab()
        # pyte retains tab stops beyond the right edge after a resize.
        self.cursor.x = min(self.cursor.x, self.columns-1)

    def scroll_up(self, count=1):
        top, bottom = self.margins or (0, self.lines-1)
        row = self.cursor.y
        self.cursor.y = bottom
        for _ in range(min(count or 1, bottom-top+1)):
            self.index()
        self.cursor.y = row

    def scroll_down(self, count=1):
        top, bottom = self.margins or (0, self.lines-1)
        row = self.cursor.y
        self.cursor.y = top
        for _ in range(min(count or 1, bottom-top+1)):
            self.reverse_index()
        self.cursor.y = row


class Stream(pyte.Stream):
    csi = dict(pyte.Stream.csi, S='scroll_up', T='scroll_down')
    events = pyte.Stream.events | {'scroll_up', 'scroll_down'}


def check_emulator():
    screen = Screen(80, 4)
    stream = Stream(screen)
    stream.feed('\x1b[1;1Hone\x1b[2;1Htwo\x1b[3;1Hthree\x1b[4;1Hfour')
    stream.feed('\x1b[2;3r\x1b[1S')
    assert [s.rstrip() for s in screen.display] == ['one', 'three', '', 'four']
    stream.feed('\x1b[1T')
    assert [s.rstrip() for s in screen.display] == ['one', '', 'three', 'four']
    screen.resize(columns=40)
    stream.feed('\x1b[2;20H\t\t\t\t|')
    assert screen.display[1].endswith('|'), 'Emulator moved a tab outside the narrow screen'


class Terminal:
    def __init__(self, binary, artifacts):
        self.artifacts = artifacts
        self.master, slave = pty.openpty()
        self.screen = Screen(80, 28)
        self.stream = Stream(self.screen)
        self.decoder = codecs.getincrementaldecoder('utf-8')(errors='replace')
        self.trace = bytearray()
        self.snapshots = []
        self.set_size(80, 28, slave)
        env = dict(os.environ, TERM='xterm-256color', COLORTERM='truecolor')
        # The fixture uses config.Default() and a temporary session, never HOME.
        def child():
            os.setsid()
            fcntl.ioctl(0, termios.TIOCSCTTY, 0)
        self.process = subprocess.Popen([str(binary)], stdin=slave, stdout=slave,
                                        stderr=slave, env=env, preexec_fn=child)
        os.close(slave)

    def set_size(self, columns, rows, fd=None):
        fcntl.ioctl(self.master if fd is None else fd, termios.TIOCSWINSZ,
                    struct.pack('HHHH', rows, columns, 0, 0))
        self.screen.resize(lines=rows, columns=columns)
        if fd is None:
            os.kill(self.process.pid, signal.SIGWINCH)

    def read(self, duration=.1):
        until = time.monotonic() + duration
        while time.monotonic() < until:
            readable, _, _ = select.select([self.master], [], [], min(.05, max(0, until-time.monotonic())))
            if not readable:
                continue
            try:
                data = os.read(self.master, 65536)
            except OSError:
                return
            if not data:
                return
            self.trace.extend(data)
            self.stream.feed(self.decoder.decode(data))
            # Reply only to terminal capability queries; never to app prompts.
            for query, reply in ((b'\x1b[c', b'\x1b[?1;2c'),
                                 (b'\x1b[?u', b'\x1b[?0u'),
                                 (b'\x1b[?2026$p', b'\x1b[?2026;2$y'),
                                 (b'\x1b]10;?', b'\x1b]10;rgb:ffff/ffff/ffff\x1b\\'),
                                 (b'\x1b]11;?', b'\x1b]11;rgb:0000/0000/0000\x1b\\')):
                if query in data:
                    os.write(self.master, reply)
            if b'\x1b[6n' in data:
                os.write(self.master, ('\x1b[%d;%dR' % (self.screen.cursor.y+1, self.screen.cursor.x+1)).encode())

    def text(self):
        return '\n'.join(self.screen.display)

    def send(self, text):
        os.write(self.master, text.encode())
        self.read(.15)

    def row(self, text):
        for i, line in enumerate(self.screen.display):
            if text in line:
                return i
        raise AssertionError('No clickable row for '+text+'\n'+self.text())

    def click(self, text):
        y = self.row(text)+1
        self.send('\x1b[<0;5;%dM\x1b[<0;5;%dm' % (y, y))

    def clipboard_payloads(self):
        return [base64.b64decode(payload).decode() for payload in
                re.findall(rb'\x1b\]52;c;([A-Za-z0-9+/=]+)\x07', self.trace)]

    def wait(self, predicate, reason, timeout=8):
        until = time.monotonic()+timeout
        while time.monotonic() < until:
            self.read(.1)
            if predicate(self.text()):
                return
            if self.process.poll() is not None:
                break
        raise AssertionError(reason+'\n'+self.text())

    def expect(self, text, timeout=8):
        self.wait(lambda screen: text in screen, 'Missing screen text: '+text, timeout)

    def snapshot(self, name):
        self.read(.15)
        (self.artifacts/(name+'.txt')).write_text(self.text()+'\n')
        self.snapshots.append(name)

    def close(self):
        if self.process.poll() is None:
            try:
                self.send('\x03\x03')
                self.process.wait(timeout=2)
            except (OSError, subprocess.TimeoutExpired):
                os.killpg(self.process.pid, signal.SIGTERM)
                try:
                    self.process.wait(timeout=2)
                except subprocess.TimeoutExpired:
                    os.killpg(self.process.pid, signal.SIGKILL)
                    self.process.wait()
        (self.artifacts/'terminal.raw').write_bytes(self.trace)
        os.close(self.master)


def message_smoke(t):
    # A drag must not turn into a click/action, even when it starts on text.
    y = t.row('Inspection complete:')+1
    t.send('\x1b[<0;5;%dM\x1b[<32;12;%dM\x1b[<0;12;%dm' % (y, y, y))
    assert 'Message actions' not in t.text(), 'Drag activated message actions'
    t.click('Inspection complete:')
    t.expect('Message actions · Assistant')
    t.snapshot('13-click-message-actions')
    t.click('Review')
    t.expect('Review · Assistant')
    t.expect('Native text selection enabled')
    t.snapshot('14-review-read-only')
    t.send('c')
    t.expect('Copy sent via OSC52')
    assert 'Inspection complete: all twelve fixture operations finished.' in t.clipboard_payloads(), 'Copy payload did not retain full message'
    t.send('\x1b')  # Review -> actions
    t.send('\x1b')  # actions -> unchanged draft
    t.expect('unfinished draft')

    t.click('Tools · 8 reads')
    t.expect('Message actions · Tool group')
    t.click('Copy commands')
    t.expect('Copy sent via OSC52')
    copied = t.clipboard_payloads()[-1]
    assert 'synthetic command: Inspect fixture file 11' in copied and 'Retained synthetic output' not in copied, 'Command copy mixed in tool output'
    t.snapshot('15-tool-group-actions')
    t.click('View tool details')
    t.expect('Tool activity')
    t.expect('Group 1/1')
    t.send('\x1b')

    t.click('› chain')
    t.expect('Message actions · Your prompt')
    t.click('Edit & resend')
    t.expect('Replace your unsent draft?')
    t.snapshot('16-protect-unsent-draft')
    t.click('Keep current draft')
    t.send('\x1b')
    t.expect('unfinished draft')

    t.send('\x07')  # Ctrl+G selects messages without changing the draft
    t.expect('Enter actions')
    t.send('\r')
    t.expect('Message actions')
    t.send('\x1b')
    t.expect('unfinished draft')


def smoke(t):
    t.expect('local smoke fixture')
    t.snapshot('01-startup-80')
    t.send('chain\r')
    t.expect('8 reads, 3 searches, 1 command')
    t.expect('all twelve fixture operations finished')
    t.snapshot('02-collapsed-80')
    assert 'Ctrl+O' in t.text(), 'Tool shortcut was not discoverable'
    assert 'Inspect fixture file' not in t.text(), 'Completed children were not collapsed'

    t.send('unfinished draft')
    t.send('\x0f')  # Ctrl+O, without losing the input draft
    t.expect('Tool activity')
    t.expect('Retained synthetic output 00')
    t.snapshot('03-inspector-80')
    t.send('\r')  # expand the selected group in the transcript
    t.send('\x1b')
    t.expect('unfinished draft')
    t.expect('Inspect fixture file 11')
    t.snapshot('04-expanded-80')
    t.send('\x0f')
    t.send('a')
    t.send('\x1b')
    t.expect('8 reads, 3 searches, 1 command')

    message_smoke(t)

    # Keep a real draft while narrowing the window and opening the inspector.
    t.set_size(40, 20)
    t.read(.3)
    t.snapshot('05-collapsed-40')
    assert 'unfinished draft' in t.text(), 'Resize lost the input draft'
    assert 'Ctrl+O' in t.text(), 'Narrow footer hid the tool shortcut'
    t.send('\x0f')
    t.expect('Tool activity')
    t.snapshot('06-inspector-40')
    assert 'Esc back' in t.text() and 'Enter expand' in t.text(), 'Narrow help hid essential controls'
    t.set_size(24, 12)
    t.read(.3)
    t.snapshot('06b-inspector-24')
    assert 'Esc' in t.text() and 'Enter expand' in t.text(), 'Very narrow help hid essential controls'
    t.send('\x1b')
    t.set_size(80, 28)
    t.read(.2)
    t.send('\x03')  # clear the idle draft
    t.send('failure\r')
    t.expect('1 failed')
    t.expect('FAIL: synthetic fixture test')
    t.snapshot('07-failure-80')
    assert '✗ command ·' not in t.text(), 'Failure row repeats the tool category'
    assert 'check error visibility' not in t.text(), 'Failure preview was not shortened'

    t.send('approval\r')
    t.expect('Request synthetic permission')
    t.send('\x07')
    t.send('r')
    t.expect('Review · Tool group')
    t.expect('the agent wants to run')
    t.snapshot('08-permission-takeover')
    assert 'Review · Tool group' not in t.text(), 'Message Review obscured approval'
    t.send('\r')  # allow only the synthetic permission; fixture never runs commands
    t.expect('Approval accepted')
    t.send('\x0f')
    t.expect('Group 3/3')
    t.send('[')
    t.expect('Group 2/3')
    t.expect('expected green, got red')
    t.expect('Trigger a harmless intentional failure to check error visibility')
    t.send(']')
    t.expect('Group 3/3')
    t.send('\x1b')

    t.send('live\r')
    t.expect('Waiting for cancellation')
    t.snapshot('09-live-80')
    t.send('\x1b[5~')  # Page Up: keep reading prior output while work runs
    t.snapshot('10-scrolled-up')
    before = t.text().splitlines()[:5]
    t.read(.6)
    assert before == t.text().splitlines()[:5], 'Live tool results moved the reader'
    t.send('\x0f')
    t.expect('Tool activity')
    t.send('\r')  # expansion below the current reading anchor
    t.send('\x1b')
    assert before == t.text().splitlines()[:5], 'Expansion below the reader moved the anchor'
    t.send('\x0f')
    t.expect('Waiting for cancellation')
    t.send('\x03')  # cancellation from the inspector
    t.expect('interrupted')
    t.snapshot('11-cancel-in-inspector')
    t.send('\x1b')
    for _ in range(8):
        t.send('\x1b[6~')
    t.expect('1 interrupted')
    assert 'scrolled up' not in t.text(), 'Page Down did not restore follow mode'
    t.expect('Waiting for cancellation')
    t.snapshot('12-interrupted-transcript')
    t.send('/clear\r')
    t.expect('new chat on local smoke fixture')
    assert 'History anchor' not in t.text() and 'Inspection complete:' not in t.text(), 'Clear left old conversation visible'
    t.snapshot('17-clear-new-chat')
    t.send('fresh\r')
    t.expect('Fresh context: 1 user messages.')
    t.snapshot('18-clear-fresh-context')
    t.send('\x04')
    t.process.wait(timeout=5)
    assert t.process.returncode == 0, 'Fixture did not exit cleanly'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--artifacts', type=Path, default=Path('/tmp/rook-tui-smoke'))
    args = parser.parse_args()
    args.artifacts.mkdir(parents=True, exist_ok=True)
    (args.artifacts/'report.json').unlink(missing_ok=True)
    check_emulator()
    with tempfile.TemporaryDirectory(prefix='rook-smoke-build-') as tmp:
        binary = Path(tmp)/'fixture'
        subprocess.run(['go', 'build', '-o', str(binary), './internal/tui/testdata/terminal-smoke'], cwd=ROOT, check=True)
        terminal = Terminal(binary, args.artifacts)
        try:
            smoke(terminal)
        except BaseException as error:
            terminal.snapshot('failure')
            (args.artifacts/'report.json').write_text(json.dumps({'status': 'failed', 'error': str(error), 'snapshots': terminal.snapshots}, indent=2)+'\n')
            raise
        finally:
            terminal.close()
        report = {'status': 'passed', 'snapshots': terminal.snapshots,
                  'provider': 'synthetic; no credentials, model requests, or real tool execution',
                  'clipboard': 'OSC52 payload verified; actual OS clipboard support is terminal-dependent'}
        (args.artifacts/'report.json').write_text(json.dumps(report, indent=2)+'\n')
        print('PASS: PTY smoke test; artifacts: '+str(args.artifacts))


if __name__ == '__main__':
    main()
