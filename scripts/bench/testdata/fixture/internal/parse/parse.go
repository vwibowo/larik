// Package parse reads inventory CSV lines.
package parse

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"invtool/internal/model"
)

// MaxQuantity is the largest quantity a single line may hold.
const MaxQuantity = 10000

// ParseQuantity parses a quantity field. It trims spaces and rejects empty
// input, non-integers, negative numbers and anything above MaxQuantity.
func ParseQuantity(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("empty quantity")
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("quantity %q: not an integer", s)
	}
	if n < 0 {
		return 0, fmt.Errorf("quantity %d: negative", n)
	}
	if n > MaxQuantity {
		return 0, fmt.Errorf("quantity %d: above %d", n, MaxQuantity)
	}
	return n, nil
}

// ParseLine parses "name,qty,price_cents".
func ParseLine(line string) (model.Item, error) {
	f := strings.Split(line, ",")
	if len(f) != 3 {
		return model.Item{}, fmt.Errorf("want 3 fields, got %d", len(f))
	}
	q, err := ParseQuantity(f[1])
	if err != nil {
		return model.Item{}, err
	}
	p, err := strconv.Atoi(strings.TrimSpace(f[2]))
	if err != nil {
		return model.Item{}, fmt.Errorf("price %q: not an integer", f[2])
	}
	return model.Item{Name: strings.TrimSpace(f[0]), Qty: q, PriceCents: p}, nil
}
