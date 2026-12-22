package report

import (
	"bytes"
	"strings"
	"testing"

	"invtool/internal/model"
)

func TestList(t *testing.T) {
	var b bytes.Buffer
	List(&b, []model.Item{{Name: "a", Qty: 1, PriceCents: 100}, {Name: "b", Qty: 2, PriceCents: 5}})
	if strings.Count(b.String(), "\n") != 2 || !strings.Contains(b.String(), "- b x2 @ $0.05") {
		t.Fatalf("got %q", b.String())
	}
}

func TestSummary(t *testing.T) {
	got := Summary([]model.Item{{Name: "a", Qty: 1, PriceCents: 100}, {Name: "b", Qty: 30, PriceCents: 5}})
	if got != "2 items, total $2.50, most valuable b" {
		t.Fatalf("got %q", got)
	}
}
