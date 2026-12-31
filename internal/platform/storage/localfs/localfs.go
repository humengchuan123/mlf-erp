package localfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/mlf-erp/mlf-erp/internal/platform/storage"
)

const (
	dirMode  = 0o750
	fileMode = 0o640
)

// LocalStore is a storage.Store backed by a directory on the local file
// system. Keys are slash-separated relative paths below the configured root.
type LocalStore struct {
	root string
}

var _ storage.Store = (*LocalStore)(nil)

// New creates a LocalStore rooted at root, creating the directory when it does
// not exist. Relative roots are resolved against the current working
// directory.
func New(root string) (*LocalStore, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, errors.New("localfs: root is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("localfs: resolve root: %w", err)
	}
	if err := os.MkdirAll(abs, dirMode); err != nil {
		return nil, fmt.Errorf("localfs: create root: %w", err)
	}
	return &LocalStore{root: abs}, nil
}

// resolveKey validates key and returns the absolute target path below root.
// Keys must be relative slash-separated paths without empty, "." or ".."
// segments, backslashes, volume names or absolute prefixes.
func (s *LocalStore) resolveKey(key string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", errors.New("localfs: key is required")
	}
	if strings.ContainsRune(key, '\x00') || strings.Contains(key, "\\") {
		return "", fmt.Errorf("localfs: invalid key %q", key)
	}
	if strings.HasPrefix(key, "/") || filepath.IsAbs(key) || filepath.VolumeName(key) != "" {
		return "", fmt.Errorf("localfs: invalid key %q", key)
	}
	for _, segment := range strings.Split(key, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("localfs: invalid key %q", key)
		}
	}
	clean := path.Clean(key)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("localfs: invalid key %q", key)
	}
	target := filepath.Join(s.root, filepath.FromSlash(clean))
	rel, err := filepath.Rel(s.root, target)
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("localfs: invalid key %q", key)
	}
	return target, nil
}

// Put atomically writes reader to key by writing a temporary file in the
// target directory and renaming it into place.
func (s *LocalStore) Put(ctx context.Context, key string, reader io.Reader, _ int64, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if reader == nil {
		return errors.New("localfs: reader is required")
	}
	target, err := s.resolveKey(key)
	if err != nil {
		return err
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("localfs: create directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return fmt.Errorf("localfs: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := io.Copy(tmp, reader); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("localfs: write %s: %w", key, err)
	}
	if err := ctx.Err(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(fileMode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("localfs: chmod %s: %w", key, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("localfs: close %s: %w", key, err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("localfs: commit %s: %w", key, err)
	}
	cleanup = false
	return nil
}

// Get opens the object stored at key. Missing objects return an error wrapping
// storage.ErrNotFound.
func (s *LocalStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	target, err := s.resolveKey(key)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(target)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", storage.ErrNotFound, key)
		}
		return nil, fmt.Errorf("localfs: open %s: %w", key, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("localfs: stat %s: %w", key, err)
	}
	if info.IsDir() {
		_ = file.Close()
		return nil, fmt.Errorf("%w: %s", storage.ErrNotFound, key)
	}
	return file, nil
}

// Delete removes the object stored at key. Missing objects are treated as a
// successful, idempotent delete.
func (s *LocalStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	target, err := s.resolveKey(key)
	if err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("localfs: delete %s: %w", key, err)
	}
	return nil
}
