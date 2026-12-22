// Package attach finds images a message refers to. A path written as @shot.png, @"my shot.png" or @~/Desktop/a.png
// that names an image file is sent to the model as an image; anything else in the text stays text.
package attach

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"larik-rook/internal/provider"
)

// MaxBytes is the largest image sent; the strictest API limit (5 MB) is the one that matters.
const MaxBytes = 5 << 20

var (
	ref = regexp.MustCompile(`(?:^|\s)@(?:"([^"]+)"|(\S+))`)
	ext = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
		".webp": "image/webp"}
)

// IsImagePath reports whether p looks like an image file by its extension.
func IsImagePath(p string) bool { _, ok := ext[strings.ToLower(filepath.Ext(p))]; return ok }

// Find reads the images text refers to. problems says why a reference that looked like an image was not sent.
func Find(text, workdir string) (imgs []provider.Image, problems []string) {
	seen := map[string]bool{}
	for _, m := range ref.FindAllStringSubmatch(text, -1) {
		raw := m[1]
		if raw == "" {
			raw = m[2]
		}
		p, ok := resolve(raw, workdir)
		if !ok || seen[p] {
			continue
		}
		seen[p] = true
		img, err := read(p)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", filepath.Base(p), err))
			continue
		}
		imgs = append(imgs, img)
	}
	return imgs, problems
}

// resolve turns a reference into the path of an existing image file. Punctuation that ended the sentence is
// tried off, so "look at @a.png." works.
func resolve(raw, workdir string) (string, bool) {
	for _, cand := range []string{raw, strings.TrimRight(raw, ".,;:!?)]}'\"")} {
		if !IsImagePath(cand) {
			continue
		}
		p := cand
		switch {
		case strings.HasPrefix(p, "~/"):
			h, err := os.UserHomeDir()
			if err != nil {
				continue
			}
			p = filepath.Join(h, p[2:])
		case !filepath.IsAbs(p):
			p = filepath.Join(workdir, p)
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	return "", false
}

func read(p string) (provider.Image, error) {
	st, err := os.Stat(p)
	if err != nil {
		return provider.Image{}, err
	}
	if st.Size() > MaxBytes {
		return provider.Image{}, fmt.Errorf("%.1f MB is over the %d MB limit", float64(st.Size())/(1<<20), MaxBytes>>20)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return provider.Image{}, err
	}
	// The bytes decide the type, not the name: a mislabelled file would be refused by the API.
	mime := http.DetectContentType(b)
	if mime != "image/png" && mime != "image/jpeg" && mime != "image/gif" && mime != "image/webp" {
		return provider.Image{}, fmt.Errorf("not an image the API accepts (%s)", mime)
	}
	return provider.Image{Name: filepath.Base(p), MIME: mime, Data: b}, nil
}

// Quote writes a path as a reference: quoted when it has spaces.
func Quote(p string) string {
	if strings.ContainsAny(p, " \t") {
		return `@"` + p + `"`
	}
	return "@" + p
}
