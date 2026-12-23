// Package fsx: file system access and watching for the project tree.
package fsx

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"selfide/internal/macos"
	"selfide/internal/store"
)

const maxFileBytes = 5 * 1024 * 1024

var IgnoredDirs = map[string]bool{".git": true, "node_modules": true, ".venv": true, "venv": true, "__pycache__": true, ".idea": true, "dist": true, "out": true, "build": true, ".next": true, ".DS_Store": true}

type DirEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
}

type Service struct{ w *watchers }

func New(emit func(ev ChangeEvent)) *Service { return &Service{w: newWatchers(emit)} }

func (s *Service) List(dir string) ([]DirEntry, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]DirEntry, 0, len(ents))
	for _, e := range ents {
		if e.Name() == ".DS_Store" {
			continue
		}
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
				isDir = st.IsDir()
			}
		}
		out = append(out, DirEntry{e.Name(), filepath.Join(dir, e.Name()), isDir})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (s *Service) Read(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if st.Size() > maxFileBytes {
		return "", fmt.Errorf("File is too large (%d MB)", st.Size()/1024/1024)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 {
		return "", errors.New("Binary file")
	}
	return string(b), nil
}

func (s *Service) Write(path, content string) error { return store.WriteAtomic(path, []byte(content)) }

func (s *Service) Create(path string, isDir bool) error {
	if isDir {
		return os.MkdirAll(path, 0o755)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}

func (s *Service) Rename(from, to string) error { return os.Rename(from, to) }

// Remove moves to the macOS Trash instead of deleting permanently.
func (s *Service) Remove(path string) (string, error) { return macos.TrashTo(path) }

func (s *Service) Exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// AllFiles: project files as relative paths; git (respects .gitignore) with a walk fallback.
func (s *Service) AllFiles(root string) []string {
	cmd := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard")
	cmd.Dir = root
	if out, err := cmd.Output(); err == nil {
		lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		if len(lines) == 1 && lines[0] == "" {
			return []string{}
		}
		return lines[:min(len(lines), 50_000)]
	}
	res := []string{}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if len(res) > 50_000 {
			return filepath.SkipAll
		}
		if p != root && IgnoredDirs[d.Name()] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			res = append(res, rel)
		}
		return nil
	})
	return res
}

// Grep runs `git <args>` in root (useGit) or `grep <args>` in dir. Exit code 1 (no matches) →
// noMatch=true. Args are built in the renderer (src/shared/search.ts); only git/grep are run.
func (s *Service) Grep(useGit bool, cwd string, args []string) (out string, noMatch bool, err error) {
	bin := "grep"
	if useGit {
		bin = "git"
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = cwd
	b, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return string(b), true, nil
	}
	if err != nil && len(b) == 0 {
		return "", false, err
	}
	return string(b), false, nil
}

func (s *Service) Watch(root string) error { return s.w.watch(root) }
func (s *Service) Unwatch(root string)     { s.w.unwatch(root) }
func (s *Service) Dispose()                { s.w.closeAll() }

// Copy copies a file or a directory tree; the destination must not exist.
func (s *Service) Copy(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists", filepath.Base(dst))
	}
	if strings.HasPrefix(dst+string(filepath.Separator), src+string(filepath.Separator)) {
		return errors.New("Cannot copy a folder into itself")
	}
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case d.Type()&os.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		default:
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(target, b, info.Mode().Perm())
		}
	})
}

// DataURL returns an image file as a data: URL for previews (attachments live outside projects).
func (s *Service) DataURL(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if st.Size() > 30*1024*1024 {
		return "", errors.New("Image is larger than 30 MB")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	mime := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".svg": "image/svg+xml", ".bmp": "image/bmp", ".heic": "image/heic", ".tiff": "image/tiff", ".tif": "image/tiff"}[strings.ToLower(filepath.Ext(path))]
	if mime == "" {
		return "", errors.New("Not an image")
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b), nil
}
