package localfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/mlf-erp/mlf-erp/internal/platform/storage"
)

func newTestStore(t *testing.T) (*LocalStore, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "exports")
	store, err := New(root)
	if err != nil {
		t.Fatalf("New(%q) error = %v", root, err)
	}
	return store, root
}

func TestNewCreatesRootDirectory(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "nested", "report-exports")
	store, err := New("  " + root + "  ")
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if store == nil {
		t.Fatal("New() returned nil store")
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatalf("stat root: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("root %q is not a directory", root)
	}
}

func TestNewRejectsEmptyRoot(t *testing.T) {
	for _, root := range []string{"", "   ", "\t\n"} {
		if _, err := New(root); err == nil {
			t.Fatalf("New(%q) returned nil error", root)
		}
	}
}

func TestNewRejectsExistingRegularFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "report-exports")
	if err := os.WriteFile(root, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}
	if _, err := New(root); err == nil {
		t.Fatalf("New(%q) on existing regular file returned nil error", root)
	}
}

func TestPutGetDeleteRoundTrip(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	content := []byte("id,name\n1,alpha\n")

	key := "tenant/t1/reports/s1/r1.csv"
	if err := store.Put(ctx, key, bytes.NewReader(content), int64(len(content)), "text/csv"); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	reader, err := store.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("Get() content = %q, want %q", got, content)
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := store.Get(ctx, key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get() after Delete() error = %v, want storage.ErrNotFound", err)
	}
}

func TestPutFailingReaderPreservesExistingObjectAndCleansTempFiles(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()
	key := "tenant/t1/reports/s1/r1.csv"
	if err := store.Put(ctx, key, strings.NewReader("original-content"), 16, "text/csv"); err != nil {
		t.Fatalf("initial Put() error = %v", err)
	}

	readErr := errors.New("simulated read failure")
	reader := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(readErr))
	if err := store.Put(ctx, key, reader, 0, "text/csv"); !errors.Is(err, readErr) {
		t.Fatalf("failing Put() error = %v, want errors.Is(readErr)", err)
	}

	stored, err := store.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get() after failed overwrite error = %v", err)
	}
	got, err := io.ReadAll(stored)
	_ = stored.Close()
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if string(got) != "original-content" {
		t.Fatalf("content after failed overwrite = %q, want %q", got, "original-content")
	}

	newKey := "tenant/t1/reports/s1/new.csv"
	if err := store.Put(ctx, newKey, iotest.ErrReader(readErr), 0, "text/csv"); !errors.Is(err, readErr) {
		t.Fatalf("failing Put() for new key error = %v, want errors.Is(readErr)", err)
	}
	if _, err := store.Get(ctx, newKey); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get() after failed new Put error = %v, want storage.ErrNotFound", err)
	}

	dir := filepath.Join(root, "tenant", "t1", "reports", "s1")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q) error = %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if len(names) != 1 || names[0] != "r1.csv" {
		t.Fatalf("directory entries = %v, want only [r1.csv] with no temp files", names)
	}
}

func TestPutOverwritesExistingObject(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	key := "overwrite/data.txt"

	if err := store.Put(ctx, key, strings.NewReader("first-version"), 13, "text/plain"); err != nil {
		t.Fatalf("first Put() error = %v", err)
	}
	if err := store.Put(ctx, key, strings.NewReader("second"), 6, "text/plain"); err != nil {
		t.Fatalf("second Put() error = %v", err)
	}

	reader, err := store.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	got, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if string(got) != "second" {
		t.Fatalf("content = %q, want %q", got, "second")
	}
}

func TestGetMissingReturnsErrNotFound(t *testing.T) {
	store, _ := newTestStore(t)
	_, err := store.Get(context.Background(), "tenant/t1/missing.csv")
	if err == nil {
		t.Fatal("Get() missing returned nil error")
	}
	if !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get() error = %v, want errors.Is(storage.ErrNotFound)", err)
	}
	if !strings.Contains(err.Error(), "tenant/t1/missing.csv") {
		t.Fatalf("Get() error = %q, want key in message", err.Error())
	}
}

func TestDeleteMissingIsIdempotent(t *testing.T) {
	store, _ := newTestStore(t)
	if err := store.Delete(context.Background(), "does/not/exist.csv"); err != nil {
		t.Fatalf("Delete() missing error = %v, want nil", err)
	}
}

func invalidKeys(base string) []string {
	return []string{
		"",
		"   ",
		"../escape.txt",
		"../../escape.txt",
		"a/../../escape.txt",
		"a/../b.txt",
		"..",
		".",
		"a/..",
		"a/./b.txt",
		"a//b.txt",
		"a/b/",
		`a\b.txt`,
		`..\escape.txt`,
		`tenant\reports\r.csv`,
		"/abs.txt",
		"/etc/passwd",
		filepath.Join(base, "absolute.txt"),
		"tenant/\x00name.csv",
	}
}

func TestRejectsInvalidKeysWithoutWritingOutsideRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	store, err := New(root)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()

	for i, key := range invalidKeys(base) {
		t.Run(fmt.Sprintf("invalid_key_%d", i), func(t *testing.T) {
			if err := store.Put(ctx, key, strings.NewReader("payload"), 7, "text/plain"); err == nil {
				t.Fatalf("Put(%q) returned nil error", key)
			}
			if _, err := store.Get(ctx, key); err == nil {
				t.Fatalf("Get(%q) returned nil error", key)
			}
			if err := store.Delete(ctx, key); err == nil {
				t.Fatalf("Delete(%q) returned nil error", key)
			}
		})
	}

	// Nothing may have been written anywhere under the sandbox base,
	// including outside the store root.
	err = filepath.WalkDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		t.Errorf("unexpected file created at %q", path)
		return nil
	})
	if err != nil {
		t.Fatalf("walk base: %v", err)
	}
}

func TestPutGetRejectTraversalKeysWithNestedRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "a", "b", "root")
	store, err := New(root)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()

	escape := filepath.Join(base, "a", "b", "escape.txt")
	for _, key := range []string{"../escape.txt", `..\escape.txt`, "../../escape.txt"} {
		if err := store.Put(ctx, key, strings.NewReader("x"), 1, "text/plain"); err == nil {
			t.Fatalf("Put(%q) returned nil error", key)
		}
	}
	if _, err := os.Stat(escape); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat escaped file: err = %v, want not exist", err)
	}
}

func TestPutCreatesNestedDirectoriesWithinRoot(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()
	key := "tenant/t1/reports/s1/r1.xlsx"

	if err := store.Put(ctx, key, strings.NewReader("xlsx-bytes"), 10, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	target := filepath.Join(root, "tenant", "t1", "reports", "s1", "r1.xlsx")
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat stored file: %v", err)
	}
	if info.IsDir() {
		t.Fatalf("%q is a directory, want file", target)
	}
	if info.Size() != 10 {
		t.Fatalf("stored file size = %d, want 10", info.Size())
	}
}

func TestCanceledContextIsRejected(t *testing.T) {
	store, _ := newTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := store.Put(ctx, "a.txt", strings.NewReader("x"), 1, "text/plain"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Put() error = %v, want context.Canceled", err)
	}
	if _, err := store.Get(ctx, "a.txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Get() error = %v, want context.Canceled", err)
	}
	if err := store.Delete(ctx, "a.txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Delete() error = %v, want context.Canceled", err)
	}
}

func TestGetDirectoryKeyReturnsErrNotFound(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	if err := store.Put(ctx, "dir/file.txt", strings.NewReader("x"), 1, "text/plain"); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if _, err := store.Get(ctx, "dir"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Get(directory) error = %v, want storage.ErrNotFound", err)
	}
}

var _ storage.Store = (*LocalStore)(nil)
