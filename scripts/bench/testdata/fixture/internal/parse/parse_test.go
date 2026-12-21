package parse

import "testing"

func TestParseQuantity(t *testing.T) {
	if n, err := ParseQuantity(" 7 "); err != nil || n != 7 {
		t.Fatalf("got %d, %v", n, err)
	}
	for _, bad := range []string{"", "x", "-1", "10001"} {
		if _, err := ParseQuantity(bad); err == nil {
			t.Errorf("ParseQuantity(%q): want error", bad)
		}
	}
}

func TestParseLine(t *testing.T) {
	it, err := ParseLine("bolt, 3, 25")
	if err != nil || it.Name != "bolt" || it.Qty != 3 || it.PriceCents != 25 {
		t.Fatalf("got %+v, %v", it, err)
	}
}
