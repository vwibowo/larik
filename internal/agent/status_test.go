package agent

import (
	"context"
	"testing"

	"larik-rook/internal/provider"
	"larik-rook/internal/session"
)

func TestUsageStatusProvenance(t *testing.T) {
	a, _ := newAgent(t, &fake{})
	a.Sess.Meta.Turn = 3
	a.Prices = &Prices{In: 1, Out: 2}
	a.account(provider.Usage{Input: 100, Output: 20})
	m := a.Sess.Meta
	if m.ContextSource != "reported" || m.ContextTurn != 3 || m.LastContext != 100 || m.CostSource != "estimated" || !m.CostKnown {
		t.Fatal(m)
	}
	a.Prices = nil
	a.account(provider.Usage{Input: 200, Output: 10, CostUSD: .10})
	if a.Sess.Meta.CostSource != "mixed" || !a.Sess.Meta.CostKnown {
		t.Fatal(a.Sess.Meta)
	}
	a.account(provider.Usage{Input: 300, Output: 5})
	if a.Sess.Meta.CostKnown {
		t.Fatal("unpriced usage must not be represented as fully priced")
	}
	if a.Sess.Meta.InputTokens != 600 || a.Sess.Meta.OutputTokens != 35 {
		t.Fatal("accounting totals changed")
	}
	a.account(provider.Usage{})
	if a.Sess.Meta.ContextSource != "" {
		t.Fatal("missing input usage claimed measured context")
	}
	if e := a.Sess.Save(); e != nil {
		t.Fatal(e)
	}
	loaded, e := session.Open(a.Sess.Dir)
	if e != nil {
		t.Fatal(e)
	}
	if loaded.Meta.CostSource != a.Sess.Meta.CostSource || loaded.Meta.CostKnown || loaded.Meta.ContextTurn != 3 {
		t.Fatal(loaded.Meta)
	}
}

func TestCompactionStatusUsesEstimateAndRestoresOnFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		s := &summarizer{summary: &provider.Response{Reply: "S", Usage: provider.Usage{Input: 777, Output: 1}}}
		if fail {
			s.summary.Reply = ""
		}
		a, _ := newAgent(t, s)
		longHistory(a, 40)
		a.Sess.Meta.LastContext, a.Sess.Meta.ContextSource, a.Sess.Meta.ContextTurn = 50000, "reported", 2
		changed, err := a.compact(context.Background(), "test")
		if fail {
			if err == nil || changed || a.Sess.Meta.ContextSource != "reported" || a.Sess.Meta.ContextTurn != 2 || a.Sess.Meta.LastContext != 50000 {
				t.Fatal(a.Sess.Meta, err)
			}
		} else if err != nil || !changed || a.Sess.Meta.ContextSource != "estimated" || a.Sess.Meta.LastContext == 777 {
			t.Fatal(a.Sess.Meta, err)
		}
	}
}

func TestRewindContextEstimateKeepsBilledUsage(t *testing.T) {
	p := &fake{}
	a, _ := newAgent(t, p)
	a.Sess.Items = []provider.Item{p.User("first"), p.User("second")}
	a.Sess.Meta.LastContext, a.Sess.Meta.ContextSource = 1000, "reported"
	a.Sess.Meta.CostUSD, a.Sess.Meta.CostSource = .12, "estimated"
	_, err := a.Rewind(Turn{Item: 1, Text: "second"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if a.Sess.Meta.ContextSource != "estimated" || a.Sess.Meta.LastContext >= 1000 || a.Sess.Meta.CostUSD != .12 {
		t.Fatal(a.Sess.Meta)
	}
}
