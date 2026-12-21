// Package format renders values for display.
package format

import "fmt"

// Money renders cents as dollars, e.g. 1234 -> "$12.34".
func Money(cents int) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
}
