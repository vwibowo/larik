package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUserImagesFormats(t *testing.T) {
	imgs := []Image{{Name: "a.png", MIME: "image/png", Data: []byte("PNGDATA")}}
	cases := []struct {
		name string
		p    interface {
			Provider
			ImageUser
		}
		want []string
	}{
		{"responses", &Responses{}, []string{`"input_image"`, `"image_url":"data:image/png;base64,UE5HREFUQQ=="`}},
		{"completions", &Completions{}, []string{`"type":"image_url"`, `"url":"data:image/png;base64,UE5HREFUQQ=="`}},
		{"anthropic", &Anthropic{}, []string{`"type":"image"`, `"media_type":"image/png"`, `"data":"UE5HREFUQQ=="`}},
	}
	for _, c := range cases {
		it := c.p.UserImages("look", imgs)
		for _, w := range c.want {
			if !strings.Contains(string(it), w) {
				t.Errorf("%s: missing %s in %s", c.name, w, it)
			}
		}
		if !json.Valid(it) {
			t.Errorf("%s: invalid JSON", c.name)
		}
		// the text of a message with images is still what a history view shows
		if role, text := c.p.Text(it); role != "user" || text != "look" {
			t.Errorf("%s: Text = %q %q", c.name, role, text)
		}
	}
}
