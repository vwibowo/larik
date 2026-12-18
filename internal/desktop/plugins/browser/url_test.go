package browser

import "testing"

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                    "",
		"example.com":         "https://example.com",
		"localhost:3000":      "http://localhost:3000",
		"myserver:8080/x":     "https://myserver:8080/x",
		"https://a.test/p":    "https://a.test/p",
		"javascript:alert(1)": "https://duckduckgo.com/?q=javascript%3Aalert%281%29",
		"foo:bar":             "https://duckduckgo.com/?q=foo%3Abar",
		"hello world":         "https://duckduckgo.com/?q=hello+world",
		"about:blank":         "about:blank",
	} {
		if got := NormalizeURL(in, ""); got != want {
			t.Errorf("NormalizeURL(%q) = %q, want %q", in, got, want)
		}
	}
}
