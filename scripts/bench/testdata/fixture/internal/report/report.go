// Package report prints inventory listings and summaries.
package report

import (
	"fmt"
	"io"

	"invtool/internal/format"
	"invtool/internal/model"
)

// List writes one "- name xQTY @ PRICE" line per item.
func List(w io.Writer, items []model.Item) {
	for _, it := range items {
		fmt.Fprintf(w, "- %s x%d @ %s\n", it.Name, it.Qty, format.Money(it.PriceCents))
	}
}

// Summary describes the item count, total value and most valuable item.
func Summary(items []model.Item) string {
	if len(items) == 0 {
		return "0 items"
	}
	top, total := items[0], 0
	for _, it := range items {
		total += it.Value()
		if it.Value() > top.Value() {
			top = it
		}
	}
	return fmt.Sprintf("%d items, total %s, most valuable %s", len(items), format.Money(total), top.Name)
}
