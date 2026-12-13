package debuginfod

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"go.kacmar.sk/debuginfod/key"
)

// race fans out a fetch to all sources in parallel and returns the first body-bearing response.
// If no source serves a body, the result is ErrNotFound when every source reported the artifact absent.
// Otherwise it is errors.Join of ErrInconclusive and every source's error, which never matches ErrNotFound.
type race struct {
	sources []source
	logger  *slog.Logger
}

func newRace(sources []source, logger *slog.Logger) *race {
	return &race{sources: sources, logger: logger}
}

func (r *race) Fetch(ctx context.Context, k key.Key) (io.ReadCloser, Metadata, error) {
	n := len(r.sources)
	cancels := make([]context.CancelFunc, n)
	results := make(chan raceResult, n)

	for i, src := range r.sources {
		srcCtx, cancel := context.WithCancel(ctx)
		cancels[i] = cancel
		go func(i int, src source, ctx context.Context) {
			body, meta, err := src.Fetch(ctx, k)
			results <- raceResult{i, body, meta, err}
		}(i, src, srcCtx)
	}

	var errs []error
	absent := 0
	for i := range n {
		res := <-results
		if res.body != nil {
			r.logger.Debug("source served",
				slog.String("key", k.String()),
				slog.Int("source", res.idx),
			)
			go drainLosers(results, cancels, res.idx, n-i-1)
			return &cancelOnClose{ReadCloser: res.body, cancel: cancels[res.idx]}, res.meta, nil
		}
		errs = append(errs, res.err)
		if errors.Is(res.err, errAbsent) {
			absent++
			r.logger.Debug("source reports absent",
				slog.String("key", k.String()),
				slog.Int("source", res.idx),
				slog.Any("error", res.err),
			)
			continue
		}
		r.logger.Debug("source failed",
			slog.String("key", k.String()),
			slog.Int("source", res.idx),
			slog.Any("error", res.err),
		)
	}
	for _, cancel := range cancels {
		cancel()
	}
	if absent == n {
		return nil, Metadata{}, ErrNotFound
	}
	return nil, Metadata{}, errors.Join(append([]error{ErrInconclusive}, errs...)...)
}

type raceResult struct {
	idx  int
	body io.ReadCloser
	meta Metadata
	err  error
}

func drainLosers(results <-chan raceResult, cancels []context.CancelFunc, winner, remaining int) {
	for i, cancel := range cancels {
		if i != winner {
			cancel()
		}
	}
	for range remaining {
		res := <-results
		if res.body != nil {
			_ = res.body.Close()
		}
	}
}

// cancelOnClose ties a context cancel to a body's Close so request resources outlive the body only until the caller finishes reading.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	c.cancel()
	return c.ReadCloser.Close()
}
