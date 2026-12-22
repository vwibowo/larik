// Package claudecli runs the Claude Code CLI as a long-lived child process that speaks line-delimited JSON
// (`claude -p --input-format stream-json --output-format stream-json`): messages go in on stdin, events come out on
// stdout, and permission requests and interrupts travel as control messages on the same two streams.
package claudecli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Event is one line the CLI printed, with its type fields split out.
type Event struct {
	Type, Subtype string
	Raw           json.RawMessage
}

// Client is a running CLI process.
type Client struct {
	// Events delivers the CLI's output in order. It is closed when the process has ended and been reaped, so Said
	// is complete by then.
	Events chan Event

	cmd    *exec.Cmd
	in     io.WriteCloser
	wmu    sync.Mutex
	mu     sync.Mutex
	stderr bytes.Buffer
	done   chan struct{}
	stop   chan struct{} // closed by Close/Kill: output is then dropped instead of waiting for a reader
	once   sync.Once
	sonce  sync.Once
}

// Start launches command with args in dir. The CLI waits for the first message on stdin. base is the environment it
// starts with (nil: this process's own); env is added to it.
func Start(command string, args []string, dir string, base []string, env map[string]string) (*Client, error) {
	cmd := exec.Command(command, args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	if base != nil {
		cmd.Env = append([]string(nil), base...)
	}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c := &Client{Events: make(chan Event, 1024), cmd: cmd, in: in, done: make(chan struct{}), stop: make(chan struct{})}
	cmd.Stderr = &tail{c}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start %q: %w", command, err)
	}
	go c.read(out)
	return c, nil
}

type tail struct{ c *Client }

func (t *tail) Write(p []byte) (int, error) {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	if t.c.stderr.Len() < 8192 {
		t.c.stderr.Write(p)
	}
	return len(p), nil
}

// Said is what the process printed on stderr.
func (c *Client) Said() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.TrimSpace(c.stderr.String())
}

func (c *Client) read(out io.Reader) {
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var h struct{ Type, Subtype string }
		line := append(json.RawMessage(nil), sc.Bytes()...)
		if json.Unmarshal(line, &h) != nil {
			continue // a log line on stdout
		}
		select {
		case c.Events <- Event{h.Type, h.Subtype, line}:
		case <-c.stop: // closed while nobody was reading: drop it
		}
	}
	c.once.Do(func() { _ = c.cmd.Wait() }) // joins the stderr copy
	close(c.done)
	close(c.Events)
}

// Write sends one JSON message.
func (c *Client) Write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.in.Write(append(b, '\n'))
	return err
}

// Done is closed when the process has ended.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close ends the process: closing stdin asks it to finish, and it is killed if it does not.
func (c *Client) Close() {
	c.sonce.Do(func() { close(c.stop) })
	_ = c.in.Close()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		_ = c.cmd.Process.Kill()
		select {
		case <-c.done:
		case <-time.After(2 * time.Second):
		}
	}
}

// Kill ends the process at once.
func (c *Client) Kill() {
	c.sonce.Do(func() { close(c.stop) })
	_ = c.cmd.Process.Kill()
}
