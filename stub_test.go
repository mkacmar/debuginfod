package debuginfod

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"sync"

	"go.kacmar.sk/debuginfod/key"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

// stubSource is a source whose Fetch behavior is controlled by a caller-supplied function.
// It records every call for inspection.
type stubSource struct {
	fetch func(ctx context.Context, k key.Key) (io.ReadCloser, error)
	meta  Metadata

	mu    sync.Mutex
	calls []key.Key
}

func newStubSource(fetch func(ctx context.Context, k key.Key) (io.ReadCloser, error)) *stubSource {
	return &stubSource{fetch: fetch}
}

func (s *stubSource) Fetch(ctx context.Context, k key.Key) (io.ReadCloser, Metadata, error) {
	s.mu.Lock()
	s.calls = append(s.calls, k)
	s.mu.Unlock()
	rc, err := s.fetch(ctx, k)
	if err != nil {
		return rc, Metadata{}, err
	}
	return rc, s.meta, nil
}

func (s *stubSource) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

// stubBytes returns a fetch function that always serves the given bytes.
func stubBytes(data []byte) func(context.Context, key.Key) (io.ReadCloser, error) {
	return func(context.Context, key.Key) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
}

// stubError returns a fetch function that always returns err.
func stubError(err error) func(context.Context, key.Key) (io.ReadCloser, error) {
	return func(context.Context, key.Key) (io.ReadCloser, error) {
		return nil, err
	}
}
