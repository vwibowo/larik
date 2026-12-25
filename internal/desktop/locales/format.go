// Package locales holds Desktop's messages, en.json, and the functions
// mygo generate writes for them, catalog_gen.go: run go tool mygo generate
// after changing a catalog. This file formats numbers the way the
// language the app shows writes them.
package locales

import "github.com/egoist/mygo/i18n"

// Number writes n with the separators of the app's language: 1,234,567.
func Number(n int64) string {
	return i18n.FormatNumber(i18n.Locale(), n, i18n.NumberOptions{})
}

// Compact writes n short and rounded, as the app's language does: 12K,
// 2.5M.
func Compact(n int64) string {
	return i18n.FormatNumber(i18n.Locale(), n, i18n.NumberOptions{Notation: i18n.CompactShort})
}
