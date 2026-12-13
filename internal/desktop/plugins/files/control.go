package files

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Control handles Files reads after the host has authorized the caller and
// supplied the selected pane's root.
func Control(root, action, path string) (any, error) {
	resolved, err := SafeControlPath(root, path)
	if err != nil {
		return nil, err
	}
	switch action {
	case "list":
		entries, err := ReadDir(context.Background(), root, resolved, false, false)
		if err != nil {
			return nil, err
		}
		if len(entries) > 200 {
			entries = entries[:200]
		}
		return entries, nil
	case "preview":
		info, err := os.Stat(resolved)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > MaxFilePreview {
			return nil, errors.New("file is not a previewable text file")
		}
		preview := ReadPreview(resolved)
		if preview.Image != nil || preview.Pdf {
			return nil, errors.New("file is not a text preview")
		}
		return map[string]any{"path": resolved, "text": preview.Text, "note": preview.Note}, nil
	default:
		return nil, errors.New("unknown Files action")
	}
}

func SafeControlPath(root, path string) (string, error) {
	if path == "" {
		path = root
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("path is outside the Files pane root")
	}
	return path, nil
}
