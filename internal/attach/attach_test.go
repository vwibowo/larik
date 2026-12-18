package attach

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// the smallest valid PNG
const png1 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

func TestFindImages(t *testing.T) {
	dir := t.TempDir()
	b, _ := base64.StdEncoding.DecodeString(png1)
	os.WriteFile(filepath.Join(dir, "a.png"), b, 0o644)
	os.WriteFile(filepath.Join(dir, "my shot.PNG"), b, 0o644)
	os.WriteFile(filepath.Join(dir, "fake.png"), []byte("not an image"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)
	text := `see @a.png. and @"my shot.PNG" and @a.png again, @notes.txt, @fake.png, @missing.png, mail me@a.png`
	imgs, problems := Find(text, dir)
	if len(imgs) != 2 || imgs[0].Name != "a.png" || imgs[1].Name != "my shot.PNG" || imgs[0].MIME != "image/png" {
		t.Fatalf("imgs: %+v", imgs)
	}
	if len(problems) != 1 || !strings.Contains(problems[0], "fake.png") {
		t.Fatalf("problems: %v", problems)
	}
}

func TestTooBigIsRefused(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "big.png"), make([]byte, MaxBytes+1), 0o644)
	imgs, problems := Find("@big.png", dir)
	if len(imgs) != 0 || len(problems) != 1 || !strings.Contains(problems[0], "limit") {
		t.Fatalf("%v %v", imgs, problems)
	}
}
