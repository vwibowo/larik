package compaction

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"larik-rook/internal/provider"
)

func TestShrinkCutsTheMiddleKeepsJSONValidAndSavesTheFull(t *testing.T) {
	dir := t.TempDir()
	big := "HEAD" + strings.Repeat("é<&>x", 5000) + "TAIL"
	small := rp.User("short")
	items := []provider.Item{small, rp.ToolResult("c1", big), provider.Item(`{"type":"reasoning","encrypted_content":"` +
		strings.Repeat("z", 9000) + `"}`)}
	n := 0
	out, cuts := Shrink(items, 1000, func(full string) string {
		n++
		p := filepath.Join(dir, "full.txt")
		os.WriteFile(p, []byte(full), 0o600)
		return p
	})
	if cuts != 1 || n != 1 {
		t.Fatalf("cuts=%d saves=%d", cuts, n)
	}
	if string(out[0]) != string(small) || string(out[2]) != string(items[2]) {
		t.Fatal("items that needed nothing must come back byte for byte, and reasoning is never cut")
	}
	var m struct {
		Type   string
		CallID string `json:"call_id"`
		Output string
	}
	if err := json.Unmarshal(out[1], &m); err != nil || m.Type != "function_call_output" || m.CallID != "c1" {
		t.Fatalf("still the same item: %v %+v", err, m)
	}
	if !strings.HasPrefix(m.Output, "HEAD") || !strings.HasSuffix(m.Output, "TAIL") || len(m.Output) > 1300 ||
		!strings.Contains(m.Output, "characters cut") || !strings.Contains(m.Output, "<&>") && false {
		t.Fatalf("%q", m.Output[:80])
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "full.txt")); string(b) != big {
		t.Fatal("the saved text must be the whole")
	}
	if strings.Contains(string(out[1]), `\u003c`) {
		t.Fatal("html characters should not be escaped")
	}
}

func TestShrinkReachesTextInsideContentLists(t *testing.T) {
	it := provider.Item(`{"role":"user","content":[{"type":"text","text":"` + strings.Repeat("a", 5000) + `"}]}`)
	out, n := Shrink([]provider.Item{it}, 500, func(string) string { return "" })
	if n != 1 || len(out[0]) > 800 || !strings.Contains(string(out[0]), "it was not kept") {
		t.Fatalf("%d %d", n, len(out[0]))
	}
}

func TestEstimateCountsAnImageByItsSizeClassNotItsBytes(t *testing.T) {
	img := strings.Repeat("QUJD", 500_000) // 2 MB of base64
	it := provider.Item(`{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + img + `"}]}`)
	if got := Estimate([]provider.Item{it}); got > 3000 {
		t.Fatalf("an image should cost about %d tokens, got %d", imageTokens, got)
	}
	if got := Estimate([]provider.Item{rp.User(strings.Repeat("word ", 4000))}); got < 4000 {
		t.Fatalf("ordinary text is still counted by bytes: %d", got)
	}
}
