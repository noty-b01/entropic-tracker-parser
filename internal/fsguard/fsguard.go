// Package fsguard provides a strictly sandboxed filesystem layer for local
// hunting session backups. Access is restricted to flat .json and .csv files
// inside the user-selected backup directory, with hard size limits and
// path-traversal protection.
package fsguard

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// MaxFileBytes caps individual backup files to 20 MiB.
const MaxFileBytes = 20 * 1024 * 1024

// FileInfo describes a backup file stored inside the sandbox directory.
type FileInfo struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"modTime"`
}

// Guard enforces directory sandboxing, filename validation, and size limits.
type Guard struct {
	mu      sync.RWMutex
	baseDir string
}

// New creates a Guard bound to baseDir (may be empty until configured by the user).
func New(baseDir string) *Guard {
	return &Guard{baseDir: strings.TrimSpace(baseDir)}
}

// SetBaseDir updates the sandbox root directory at runtime.
func (g *Guard) SetBaseDir(dir string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.baseDir = strings.TrimSpace(dir)
}

// BaseDir returns the current sandbox root directory.
func (g *Guard) BaseDir() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.baseDir
}

// resolveSafe validates that name is a flat .json or .csv filename and resolves
// it strictly inside the configured sandbox directory.
func (g *Guard) resolveSafe(name string) (string, error) {
	base := g.BaseDir()
	if base == "" {
		return "", errors.New("saved_sessions_dir is not configured")
	}
	if name == "" || strings.ContainsAny(name, `/\:`+"\x00") || name == "." || name == ".." {
		return "", errors.New("invalid filename")
	}

	clean := filepath.Clean(name)
	if filepath.Base(clean) != clean {
		return "", errors.New("directory traversal is forbidden")
	}

	ext := strings.ToLower(filepath.Ext(clean))
	if ext != ".json" && ext != ".csv" {
		return "", errors.New("only .json and .csv files are allowed")
	}

	absBase, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absBase, 0o755); err != nil {
		return "", err
	}

	absTarget := filepath.Join(absBase, clean)
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", errors.New("resolved path escapes sandbox")
	}
	return absTarget, nil
}

// Write atomically writes content to a validated file inside the sandbox.
func (g *Guard) Write(name string, content string) error {
	if len(content) > MaxFileBytes {
		return errors.New("file exceeds maximum size (20 MiB)")
	}
	target, err := g.resolveSafe(name)
	if err != nil {
		return err
	}

	// Use a unique temporary file in the target directory to stay safe under
	// concurrent writes and guarantee atomic replacement on Windows.
	tmpFile, err := os.CreateTemp(filepath.Dir(target), ".et-backup-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()

	if _, err := tmpFile.WriteString(content); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	_ = os.Chmod(tmpName, 0o644)

	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// Read returns the contents of a validated file inside the sandbox,
// enforcing MaxFileBytes during the read to avoid TOCTOU races.
func (g *Guard) Read(name string) (string, error) {
	target, err := g.resolveSafe(name)
	if err != nil {
		return "", err
	}

	f, err := os.Open(target)
	if err != nil {
		return "", err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() > MaxFileBytes {
		return "", errors.New("file exceeds maximum size (20 MiB)")
	}

	raw, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) > MaxFileBytes {
		return "", errors.New("file exceeds maximum size (20 MiB)")
	}
	return string(raw), nil
}

// List returns metadata for all .json and .csv files in the sandbox directory.
func (g *Guard) List() ([]FileInfo, error) {
	base := g.BaseDir()
	if base == "" {
		return nil, errors.New("saved_sessions_dir is not configured")
	}

	entries, err := os.ReadDir(base)
	if err != nil {
		if os.IsNotExist(err) {
			return []FileInfo{}, nil
		}
		return nil, err
	}

	out := make([]FileInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".json" && ext != ".csv" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, FileInfo{
			Name:    e.Name(),
			Size:    info.Size(),
			ModTime: info.ModTime().UnixMilli(),
		})
	}
	return out, nil
}

// Delete removes a validated file from the sandbox directory.
func (g *Guard) Delete(name string) error {
	target, err := g.resolveSafe(name)
	if err != nil {
		return err
	}
	return os.Remove(target)
}