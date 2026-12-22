package format

import "testing"

func TestMoney(t *testing.T) {
	for in, want := range map[int]string{0: "$0.00", 5: "$0.05", 1234: "$12.34", -250: "-$2.50"} {
		if got := Money(in); got != want {
			t.Errorf("Money(%d) = %q, want %q", in, got, want)
		}
	}
}
