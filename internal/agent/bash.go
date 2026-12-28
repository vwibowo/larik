package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"larik/internal/sandbox"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// BashSpec is the one tool the model gets.
func BashSpec(user string) (name, desc string, params map[string]any) {
	return "bash", fmt.Sprintf("Run a bash command (bash -lc) as %s in the workdir. Returns combined stdout+stderr "+
		"and the exit code; the process group is killed after timeout_s seconds. For a job that should keep running, "+
		"start it detached and log to a file: nohup CMD > LOG 2>&1 &  then read LOG later.", user), map[string]any{
		"type": "object",
		"properties": map[string]any{
			"command":     map[string]any{"type": "string"},
			"timeout_s":   map[string]any{"type": "integer", "description": "seconds before the command is killed"},
			"description": map[string]any{"type": "string", "description": "Required: what this command does, in active voice, 5-10 words for simple commands."},
		},
		"required":             []string{"command", "description"},
		"additionalProperties": false,
	}
}

// RunBash runs cmd as the person, with no confinement, writing output to outfile, and returns the text shown. The
// interface's "!" command uses it: those are the person's own commands, not the model's.
func RunBash(ctx context.Context, cmd, workdir, outfile string, timeout time.Duration, maxChars int) (string, error) {
	return runBash(ctx, nil, "", cmd, workdir, outfile, timeout, maxChars, nil)
}

// runBash runs the model's command, through conf when one is on. env is added to the command's environment.
func runBash(ctx context.Context, conf *sandbox.Confinement, sessionDir, cmd, workdir, outfile string, timeout time.Duration,
	maxChars int, env []string, outcome ...func(string)) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	f, err := os.Create(outfile)
	if err != nil {
		return "", err
	}
	defer f.Close()
	tailN := maxChars
	if tailN <= 0 {
		tailN = 64 << 10
	}
	w := &capWriter{f: f, limit: maxOutputFile, tailN: tailN}
	c := conf.Command(cmd, workdir, sessionDir)
	if len(env) > 0 {
		if c.Env == nil {
			c.Env = os.Environ()
		}
		c.Env = append(c.Env, env...) // later entries win
	}
	c.Dir, c.Stdout, c.Stderr = workdir, w, w
	c.WaitDelay = 250 * time.Millisecond
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // own group so the kill reaches children
	start := time.Now()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := c.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	killed := false
	kill := func() { _ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	select {
	case err = <-done:
	case <-time.After(timeout):
		killed = true
		kill()
		err = <-done
	case <-ctx.Done():
		kill()
		<-done
		return "", ctx.Err()
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		kill()
	}
	text, readErr := w.excerpt(maxChars, outfile)
	if readErr != nil {
		return "", readErr
	}
	dur := time.Since(start).Seconds()
	tail := fmt.Sprintf("[exit %d, %.1fs]", c.ProcessState.ExitCode(), dur)
	if killed {
		tail = fmt.Sprintf("[killed after %ds timeout]", int(timeout.Seconds()))
	}
	if text != "" && text[len(text)-1] != '\n' {
		text += "\n"
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		tail += "; inherited output pipe stayed open, remaining process group stopped"
	}
	state := "completed"
	if err != nil || killed {
		state = "failed"
	}
	for _, f := range outcome {
		if f != nil {
			f(state)
		}
	}
	return text + tail, nil
}

// maxOutputFile bounds what one command may write to its output file, so a runaway command cannot fill the disk or
// be read back into memory whole.
const maxOutputFile = 32 << 20

// capWriter saves the start of the output (up to limit bytes) and remembers the last tailN bytes after that, so the
// end of a long output, usually the useful part, is still shown.
type capWriter struct {
	mu      sync.Mutex
	f       *os.File
	limit   int64
	written int64
	dropped int64
	tailN   int
	tail    []byte
	tailPos int // next ring write position
}

func (w *capWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	rest := p
	if room := w.limit - w.written; room > 0 {
		n := min(int64(len(p)), room)
		written, err := w.f.Write(p[:n])
		w.written += int64(written)
		if err != nil {
			return written, err
		}
		if int64(written) != n {
			return written, io.ErrShortWrite
		}
		rest = p[n:]
	}
	if len(rest) > 0 {
		w.dropped += int64(len(rest))
		if w.tailN > 0 {
			if len(w.tail) != w.tailN {
				w.tail = make([]byte, w.tailN)
			}
			if len(rest) >= w.tailN {
				copy(w.tail, rest[len(rest)-w.tailN:])
				w.tailPos = 0
			} else {
				n := copy(w.tail[w.tailPos:], rest)
				copy(w.tail, rest[n:])
				w.tailPos = (w.tailPos + len(rest)) % w.tailN
			}
		}

	}
	return len(p), nil
}

// text joins the saved start and the remembered end, saying how much was not saved.
func (w *capWriter) text(saved string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dropped == 0 {
		return saved
	}
	tail := w.tailBytes()
	return saved + w.overflowNote(len(tail)) + string(tail)
}

// TruncateMiddle keeps the head and tail of text and points to the full file for the rest.
func TruncateMiddle(text string, limit int, fullPath string) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	half := limit / 2
	return text[:half] + fmt.Sprintf("\n…[%d chars omitted; full output: %s]…\n", len(text)-limit, fullPath) + text[len(text)-half:]
}

// tailBytes/overflowNote are called with mu held after the process has stopped.
func (w *capWriter) tailBytes() []byte {
	n := min(int64(len(w.tail)), w.dropped)
	if n <= 0 {
		return nil
	}
	out := make([]byte, int(n))
	if w.dropped < int64(w.tailN) {
		copy(out, w.tail[:n])
	} else {
		p := copy(out, w.tail[w.tailPos:])
		copy(out[p:], w.tail[:w.tailPos])
	}
	return out
}
func (w *capWriter) overflowNote(tailLen int) string {
	if w.dropped == 0 {
		return ""
	}
	return fmt.Sprintf("\n…[output file limit of %d MiB reached; %d bytes were not saved]…\n", w.limit>>20, w.dropped-int64(tailLen))
}

// excerpt reads only selected head/tail ranges, not the entire (up to 32 MiB)
// output file just to return a small excerpt. The logical output is identical to text().
func (w *capWriter) excerpt(limit int, path string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	tail := w.tailBytes()
	note := w.overflowNote(len(tail))
	file, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer file.Close()
	type segment struct {
		r io.ReaderAt
		n int64
	}
	segments := []segment{{file, w.written}, {strings.NewReader(note), int64(len(note))}, {bytes.NewReader(tail), int64(len(tail))}}
	total := w.written + int64(len(note)+len(tail))
	readRange := func(offset, n int64) (string, error) {
		out := make([]byte, int(n))
		written := 0
		for _, s := range segments {
			if offset >= s.n {
				offset -= s.n
				continue
			}
			size := min(n-int64(written), s.n-offset)
			if size > 0 {
				got, e := s.r.ReadAt(out[written:written+int(size)], offset)
				written += got
				if e != nil && e != io.EOF {
					return "", e
				}
				if int64(got) != size {
					return "", io.ErrUnexpectedEOF
				}
			}
			offset = 0
			if int64(written) == n {
				break
			}
		}
		return string(out), nil
	}
	if limit <= 0 || total <= int64(limit) {
		return readRange(0, total)
	}
	half := int64(limit / 2)
	head, e := readRange(0, half)
	if e != nil {
		return "", e
	}
	end, e := readRange(total-half, half)
	if e != nil {
		return "", e
	}
	return head + fmt.Sprintf("\n…[%d chars omitted; full output: %s]…\n", total-int64(limit), path) + end, nil
}
