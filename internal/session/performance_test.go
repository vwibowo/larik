package session

import (
	"encoding/json"
	"fmt"
	"larik-rook/internal/provider"
	"strings"
	"testing"
)

func BenchmarkSessionCycle(b *testing.B) {
	for _, n := range []int{128 << 10, 1 << 20, 8 << 20} {
		b.Run(fmt.Sprintf("%dKiB", n>>10), func(b *testing.B) {
			s, e := Open(b.TempDir())
			if e != nil {
				b.Fatal(e)
			}
			raw, _ := json.Marshal(map[string]any{"role": "user", "content": strings.Repeat("ordinary text line\n", n/19)})
			s.Items = []provider.Item{raw}
			if e = s.Save(); e != nil {
				b.Fatal(e)
			}
			b.SetBytes(int64(len(raw)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.AdoptEdit()
				s.AdoptEdit()
				if e = s.Save(); e != nil {
					b.Fatal(e)
				}
				if e = s.MarkGood(); e != nil {
					b.Fatal(e)
				}
			}
		})
	}
}
