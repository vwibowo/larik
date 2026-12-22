// Package store keeps items in memory.
package store

import "invtool/internal/model"

// Store is an ordered collection of items.
type Store struct{ items []model.Item }

// Add appends an item, merging quantity into an existing item with the same name.
func (s *Store) Add(it model.Item) {
	for i := range s.items {
		if s.items[i].Name == it.Name {
			s.items[i].Qty += it.Qty
			return
		}
	}
	s.items = append(s.items, it)
}

// Remove deletes the named item and reports whether it existed.
func (s *Store) Remove(name string) bool {
	for i := range s.items {
		if s.items[i].Name == name {
			s.items = append(s.items[:i], s.items[i+1:]...)
			return true
		}
	}
	return false
}

// Items returns a copy of the items.
func (s *Store) Items() []model.Item { return append([]model.Item(nil), s.items...) }

// Total is the summed value in cents.
func (s *Store) Total() int {
	t := 0
	for _, it := range s.items {
		t += it.Value()
	}
	return t
}

// ApplyDiscount lowers every price by percent (0-100), rounding down.
func (s *Store) ApplyDiscount(percent int) {
	for i := range s.items {
		s.items[i].PriceCents = s.items[i].PriceCents * (100 - percent) / 100
	}
}
