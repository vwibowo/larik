package browser

import (
	"net/url"
	"strings"
)

func NormalizeURL(input, searchEngine string) string {
	input = strings.TrimSpace(input)
	if input == "" {
		return ""
	}
	if strings.Contains(input, "://") || input == "about:blank" {
		u, err := url.Parse(input)
		if err != nil {
			return ""
		}
		if u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "file" || input == "about:blank" {
			return input
		}
		return ""
	}
	if !strings.ContainsAny(input, " \t\r\n") && (strings.Contains(input, ".") || strings.HasPrefix(input, "localhost") || strings.Contains(input, ":")) {
		scheme := "https://"
		if strings.HasPrefix(input, "localhost") || strings.HasPrefix(input, "127.") || strings.HasPrefix(input, "[::1]") {
			scheme = "http://"
		}
		return scheme + input
	}
	base := map[string]string{"google": "https://www.google.com/search?q=", "bing": "https://www.bing.com/search?q="}[searchEngine]
	if base == "" {
		base = "https://duckduckgo.com/?q="
	}
	return base + url.QueryEscape(input)
}

func AllowedURL(input string) bool {
	u, err := url.Parse(input)
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "file" || u.Scheme == "blob" || u.Scheme == "data" || input == "about:blank"
}
