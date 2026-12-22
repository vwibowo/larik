package report

import (
	"strings"
	"testing"
)

func TestHiddenSummaryEmpty(t *testing.T) {
	if got := Summary(nil); !strings.HasPrefix(got, "0 items") {
		t.Fatalf("Summary(nil) = %q, want prefix \"0 items\"", got)
	}
}
