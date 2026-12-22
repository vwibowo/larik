package main

import (
	"os/exec"
	"testing"
)

func TestMedian(t *testing.T) {
	for _, tc := range []struct {
		xs   []float64
		want float64
	}{
		{[]float64{1}, 1}, {[]float64{1, 3}, 2}, {[]float64{1, 3, 7}, 3},
	} {
		if got := median(tc.xs); got != tc.want {
			t.Fatalf("median(%v)=%v; want %v", tc.xs, got, tc.want)
		}
	}
}
func TestShellQuote(t *testing.T) {
	for _, value := range []string{"", "with spaces", "apostrophe's", "$(echo unwanted); *", "two\nlines"} {
		out, err := exec.Command("bash", "-c", "printf '%s' "+quote(value)).Output()
		if err != nil || string(out) != value {
			t.Fatalf("quote(%q) roundtrip=%q, err=%v", value, out, err)
		}
	}
}
