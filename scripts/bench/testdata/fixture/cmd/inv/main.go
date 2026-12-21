// Command inv loads an inventory CSV and prints a listing and summary.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	"invtool/internal/parse"
	"invtool/internal/report"
	"invtool/internal/store"
)

func main() {
	file := flag.String("file", "testdata/items.csv", "inventory CSV (name,qty,price_cents)")
	discount := flag.Int("discount", 0, "percent discount to apply")
	flag.Parse()
	if err := run(*file, *discount); err != nil {
		fmt.Fprintln(os.Stderr, "inv:", err)
		os.Exit(1)
	}
}

func run(path string, discount int) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var s store.Store
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		it, err := parse.ParseLine(line)
		if err != nil {
			return fmt.Errorf("line %d: %w", n, err)
		}
		s.Add(it)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	s.ApplyDiscount(discount)
	report.List(os.Stdout, s.Items())
	fmt.Println(report.Summary(s.Items()))
	return nil
}
