// Command larik runs Larik Desktop. The agent comes back when larik-rook
// is merged in.
package main

import (
	"fmt"
	"os"
)

var version = "3.6.0"

func main() {
	if len(os.Args) < 2 || os.Args[1] != "desktop" {
		fmt.Fprintln(os.Stderr, "Usage: larik desktop   (see larik desktop -h)")
		os.Exit(2)
	}
	if err := runDesktop(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "larik:", err)
		os.Exit(1)
	}
}
