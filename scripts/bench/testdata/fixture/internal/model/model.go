// Package model holds the inventory domain types.
package model

// Item is one inventory line.
type Item struct {
	Name       string
	Qty        int
	PriceCents int
}

// Value is the item's total value in cents.
func (i Item) Value() int { return i.Qty * i.PriceCents }
