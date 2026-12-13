package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// downloadNames reserves destinations while concurrent downloads are starting.
var downloadNames = struct {
	sync.Mutex
	active map[string]bool
}{active: map[string]bool{}}

// DownloadPath avoids replacing an existing file at a custom destination.
func DownloadPath(folder, suggested string) (string, error) {
	if folder == "" {
		return "", nil
	}
	info, err := os.Stat(folder)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", folder)
	}
	name := filepath.Base(filepath.Clean("/" + strings.ReplaceAll(suggested, `\`, "/")))
	if name == "/" || name == "." || name == "" {
		name = "download"
	}
	path := filepath.Join(folder, name)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	downloadNames.Lock()
	defer downloadNames.Unlock()
	for i := 1; ; i++ {
		candidate := path
		if i > 1 {
			candidate = filepath.Join(folder, base+" ("+strconv.Itoa(i)+")"+ext)
		}
		if downloadNames.active[candidate] {
			continue
		}
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			downloadNames.active[candidate] = true
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
}

func ReleaseDownloadPath(path string) {
	downloadNames.Lock()
	delete(downloadNames.active, path)
	downloadNames.Unlock()
}

func DownloadDestination(ask bool, folder, suggested string, choose func(string) (string, error)) (path string, canceled bool, err error) {
	if ask {
		path, err = choose(suggested)
		return path, path == "" || err != nil, err
	}
	path, err = DownloadPath(folder, suggested)
	return path, false, err
}
