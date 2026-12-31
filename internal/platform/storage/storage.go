package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrNotFound is returned by Store.Get when the requested object does not
// exist.
var ErrNotFound = errors.New("storage object not found")

type Object struct {
	Key         string
	Size        int64
	ContentType string
	UpdatedAt   time.Time
}

type Store interface {
	Put(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}
