package store

import (
	"testing"

	"invtool/internal/model"
)

func TestAddMerges(t *testing.T) {
	var s Store
	s.Add(model.Item{Name: "nut", Qty: 2, PriceCents: 10})
	s.Add(model.Item{Name: "nut", Qty: 3, PriceCents: 10})
	if got := s.Items(); len(got) != 1 || got[0].Qty != 5 {
		t.Fatalf("got %+v", got)
	}
}

func TestRemove(t *testing.T) {
	var s Store
	s.Add(model.Item{Name: "nut", Qty: 1, PriceCents: 1})
	if !s.Remove("nut") || s.Remove("nut") {
		t.Fatal("remove semantics")
	}
}

func TestApplyDiscount(t *testing.T) {
	var s Store
	s.Add(model.Item{Name: "gear", Qty: 2, PriceCents: 1000})
	s.ApplyDiscount(25)
	if got := s.Total(); got != 1500 {
		t.Fatalf("Total after 25%% discount = %d, want 1500", got)
	}
}
