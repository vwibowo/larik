package compaction

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"larik-rook/internal/provider"
)

// Summarizing needs a point to cut at, and sometimes there is none: the whole transcript is one message and one
// result, or what is left after the cut is itself bigger than the window (a huge paste, a command that printed a
// book). Shrink handles that without a model call: it cuts the middle out of any oversized text and keeps the full
// text in a file the model can read with bash.

// textKeys are the JSON keys that hold text in every API's items: tool output, message content, text parts. Other
// strings (ids, tool-call arguments, encoded images) are never touched, so an item stays valid for its API.
var textKeys = map[string]bool{"output": true, "content": true, "text": true}

// Shrink returns items with every text longer than maxChars cut to its first and last maxChars/2 characters. save
// stores the full text and returns where, for the note left in its place. n is how many texts were cut; items that
// needed nothing are returned byte for byte.
func Shrink(items []provider.Item, maxChars int, save func(full string) string) (out []provider.Item, n int) {
	out = make([]provider.Item, len(items))
	for i, it := range items {
		out[i] = it
		var v any
		dec := json.NewDecoder(bytes.NewReader(it))
		dec.UseNumber() // keep numbers exactly as they were
		if dec.Decode(&v) != nil {
			continue
		}
		c := 0
		v = cut(v, maxChars, save, &c)
		if c == 0 {
			continue
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if enc.Encode(v) != nil {
			continue
		}
		out[i] = bytes.TrimRight(buf.Bytes(), "\n")
		n += c
	}
	return out, n
}

func cut(v any, max int, save func(string) string, n *int) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if s, ok := e.(string); ok && textKeys[k] && len(s) > max {
				x[k] = middle(s, max, save(s))
				*n++
			} else {
				x[k] = cut(e, max, save, n)
			}
		}
	case []any:
		for i, e := range x {
			x[i] = cut(e, max, save, n)
		}
	}
	return v
}

// middle keeps the head and tail of s, on rune boundaries.
func middle(s string, max int, path string) string {
	half := max / 2
	head, tail := s[:half], s[len(s)-half:]
	for len(head) > 0 && !utf8.ValidString(head) {
		head = head[:len(head)-1]
	}
	for len(tail) > 0 && !utf8.ValidString(tail) {
		tail = tail[1:]
	}
	where := "it was not kept"
	if path != "" {
		where = "the full text is in " + path
	}
	return head + fmt.Sprintf("\n[… %d characters cut to fit the context; %s …]\n", len(s)-len(head)-len(tail), where) + tail
}

// minPayload is the shortest run of base64 characters counted as an encoded image or file.
const minPayload = 4000

// imageTokens is what an encoded image is counted as, a typical size for one.
const imageTokens = 1500

func isB64(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '='
}

// estimateItem is Estimate for one item, with encoded images (a long base64 run after "base64," or "data":") counted
// as an image each rather than by their bytes, which would overstate them tenfold. Other long unbroken text, a hex
// dump say, is real text and counts by its bytes.
func estimateItem(it provider.Item) int {
	n, start := len(it), -1
	flush := func(end int) {
		if start >= 0 && end-start >= minPayload {
			pre := it[max(0, start-8):start]
			if bytes.HasSuffix(pre, []byte("base64,")) || bytes.HasSuffix(pre, []byte(`"data":"`)) {
				n += imageTokens*4 - (end - start)
			}
		}
		start = -1
	}
	for i, c := range it {
		if isB64(c) {
			if start < 0 {
				start = i
			}
		} else {
			flush(i)
		}
	}
	flush(len(it))
	return n / 4
}
