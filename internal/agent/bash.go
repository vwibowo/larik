package agent

import (
	"context"
	"fmt"
	"larik-rook/internal/sandbox"
	"os"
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
	return runBash(ctx, nil, "", cmd, workdir, outfile, timeout, maxChars)
}

// runBash runs the model's command, through conf when one is on.
func runBash(ctx context.Context, conf *sandbox.Confinement, sessionDir, cmd, workdir, outfile string, timeout time.Duration,
	maxChars int) (string, error) {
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
	c.Dir, c.Stdout, c.Stderr = workdir, w, w
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // own group so the kill reaches children
	start := time.Now()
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
	raw, _ := os.ReadFile(outfile) // at most maxOutputFile bytes: the writer stops saving there
	text := TruncateMiddle(w.text(string(raw)), maxChars, outfile)
	dur := time.Since(start).Seconds()
	tail := fmt.Sprintf("[exit %d, %.1fs]", c.ProcessState.ExitCode(), dur)
	if killed {
		tail = fmt.Sprintf("[killed after %ds timeout]", int(timeout.Seconds()))
	}
	if text != "" && text[len(text)-1] != '\n' {
		text += "\n"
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
}

func (w *capWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	rest := p
	if room := w.limit - w.written; room > 0 {
		n := min(int64(len(p)), room)
		if _, err := w.f.Write(p[:n]); err != nil {
			return 0, err
		}
		w.written += n
		rest = p[n:]
	}
	if len(rest) > 0 {
		w.dropped += int64(len(rest))
		w.tail = append(w.tail, rest...)
		if len(w.tail) > w.tailN {
			w.tail = append([]byte(nil), w.tail[len(w.tail)-w.tailN:]...)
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
	lost := w.dropped - int64(len(w.tail))
	return saved + fmt.Sprintf("\n…[output file limit of %d MiB reached; %d bytes were not saved]…\n", w.limit>>20, lost) + string(w.tail)
}

// TruncateMiddle keeps the head and tail of text and points to the full file for the rest.
func TruncateMiddle(text string, limit int, fullPath string) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	half := limit / 2
	return text[:half] + fmt.Sprintf("\n…[%d chars omitted; full output: %s]…\n", len(text)-limit, fullPath) + text[len(text)-half:]
}
