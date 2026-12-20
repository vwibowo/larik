package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCapWriterKeepsStartAndEnd(t *testing.T) {
	f, _ := os.Create(filepath.Join(t.TempDir(), "o.txt"))
	defer f.Close()
	w := &capWriter{f: f, limit: 10, tailN: 5}
	w.Write([]byte("0123456789"))
	w.Write([]byte("abcdefghij"))
	w.Write([]byte("KLMNO"))
	raw, _ := os.ReadFile(f.Name())
	if string(raw) != "0123456789" {
		t.Fatalf("file has %q", raw)
	}
	got := w.text(string(raw))
	if !strings.HasPrefix(got, "0123456789") || !strings.HasSuffix(got, "KLMNO") || !strings.Contains(got, "10 bytes were not saved") {
		t.Fatalf("text %q", got)
	}
}

func TestRunBashOutputFileIsBounded(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out.txt")
	// ~48 MiB of output, more than maxOutputFile.
	text, err := RunBash(context.Background(), "yes 0123456789abcdef | head -c 50000000", t.TempDir(), out, 30*time.Second, 1000)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(out)
	if st.Size() > maxOutputFile {
		t.Fatalf("output file is %d bytes, limit %d", st.Size(), maxOutputFile)
	}
	if len(text) > 2000 || !strings.Contains(text, "[exit 0") {
		t.Fatalf("shown text is %d chars: %.200q", len(text), text)
	}
}

func TestRangeExcerptMatchesFullLogicalOutput(t *testing.T) {
	for _, tailN := range []int{0, 1, 5, 100} {
		for _, limit := range []int{0, 1, 2, 7, 20, 1000} {
			f, _ := os.Create(filepath.Join(t.TempDir(), "out"))
			w := &capWriter{f: f, limit: 10, tailN: tailN}
			for _, part := range []string{"012", "3456789", "abcd", "efghijklmnop", "Q", "RSTUV"} {
				if _, e := w.Write([]byte(part)); e != nil {
					t.Fatal(e)
				}
			}
			raw, _ := os.ReadFile(f.Name())
			want := TruncateMiddle(w.text(string(raw)), limit, f.Name())
			got, e := w.excerpt(limit, f.Name())
			_ = f.Close()
			if e != nil || got != want {
				t.Fatalf("tail=%d limit=%d got %q want %q err %v", tailN, limit, got, want, e)
			}
		}
	}
}
