package trace

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// Page is a slice of a session's trace read from a byte offset. Next is the offset to ask for next; Reset means
// the file rotated (or shrank) since that offset, so the reader should drop what it had and start over.
type Page struct {
	Events []json.RawMessage `json:"events"`
	Next   int64             `json:"next"`
	Reset  bool              `json:"reset,omitempty"`
	Size   int64             `json:"size"`
}

// MaxPage bounds one read, so a large trace is fetched in pieces.
const MaxPage = 4 << 20

// Read returns the complete lines of dir's trace.jsonl from offset on, at most MaxPage bytes. A partial last line
// (being written) is left for the next read.
func Read(dir string, offset int64) (Page, error) { return readFile(dir, File, offset) }

// ReadRotated reads the previous generation, trace.1.jsonl, the same way.
func ReadRotated(dir string, offset int64) (Page, error) { return readFile(dir, Rotated, offset) }

func readFile(dir, name string, offset int64) (Page, error) {
	f, err := os.Open(filepath.Join(dir, name))
	if os.IsNotExist(err) {
		return Page{Events: []json.RawMessage{}, Next: 0, Reset: offset > 0}, nil
	}
	if err != nil {
		return Page{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Page{}, err
	}
	p := Page{Events: []json.RawMessage{}, Size: st.Size()}
	if offset < 0 || offset > st.Size() {
		offset, p.Reset = 0, true
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return Page{}, err
	}
	r := bufio.NewReaderSize(io.LimitReader(f, MaxPage), 64<<10)
	next := offset
	for {
		line, err := r.ReadBytes('\n')
		if err != nil { // EOF, or a partial line: not consumed
			break
		}
		next += int64(len(line))
		line = bytes.TrimSpace(line)
		if len(line) > 0 && json.Valid(line) {
			p.Events = append(p.Events, json.RawMessage(slices.Clone(line)))
		}
	}
	if next == offset && len(p.Events) == 0 && st.Size()-offset > MaxPage {
		next = st.Size() // one line longer than a page: skip it rather than stall
	}
	p.Next = next
	return p, nil
}

// Exists reports whether dir has a trace.
func Exists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, File))
	return err == nil
}
