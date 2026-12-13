package debuginfod

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"go.kacmar.sk/debuginfod/key"
)

var (
	errPermanent = errors.New("permanent failure")
	errAbsent    = fmt.Errorf("artifact absent: %w", errPermanent)
)

// upstream fetches artifacts from a single debuginfod server.
type upstream struct {
	serverURL  *url.URL
	httpClient *http.Client
	userAgent  string
}

func (s *upstream) Fetch(ctx context.Context, k key.Key) (io.ReadCloser, Metadata, error) {
	redactedURL := s.serverURL.Redacted()
	endpoint := s.serverURL.String() + buildURLPath(k)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, Metadata{}, fmt.Errorf("%s: %w", redactedURL, err)
	}
	req.Header.Set("User-Agent", s.userAgent)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, Metadata{}, fmt.Errorf("%s: %w", redactedURL, err)
	}

	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
			return nil, Metadata{}, fmt.Errorf("%s: server returned %d: %w", redactedURL, resp.StatusCode, errAbsent)
		case resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests:
			return nil, Metadata{}, fmt.Errorf("%s: server returned %d", redactedURL, resp.StatusCode)
		default:
			return nil, Metadata{}, fmt.Errorf("%s: server returned %d: %w", redactedURL, resp.StatusCode, errPermanent)
		}
	}

	return resp.Body, parseMetadata(resp.Header), nil
}

// parseMetadata extracts the X-DEBUGINFOD-* response headers into a Metadata.
// Parsing is best-effort: malformed values leave their field zero rather than failing the fetch.
func parseMetadata(h http.Header) Metadata {
	meta := Metadata{
		File:    h.Get("X-DEBUGINFOD-FILE"),
		Archive: h.Get("X-DEBUGINFOD-ARCHIVE"),
	}
	if size, err := strconv.ParseInt(h.Get("X-DEBUGINFOD-SIZE"), 10, 64); err == nil {
		meta.Size = size
	}
	if sig, err := hex.DecodeString(h.Get("X-DEBUGINFOD-IMASIGNATURE")); err == nil && len(sig) > 0 {
		meta.IMASignature = sig
	}
	return meta
}

// buildURLPath returns the debuginfod URL path for k. It assumes k is already validated.
func buildURLPath(k key.Key) string {
	base := "/buildid/" + k.BuildID() + "/" + k.Kind().String()
	switch k.Kind() {
	case key.KindSource:
		return base + escapeSourcePath(k.Qualifier())
	case key.KindSection:
		return base + "/" + url.PathEscape(k.Qualifier())
	}
	return base
}

func escapeSourcePath(path string) string {
	parts := strings.Split(path, "/")
	for i, segment := range parts {
		parts[i] = url.PathEscape(segment)
	}
	return strings.Join(parts, "/")
}

func normalizeServerURLs(urls []string) ([]*url.URL, error) {
	seen := make(map[string]struct{}, len(urls))
	out := make([]*url.URL, 0, len(urls))
	for i, raw := range urls {
		parsed, err := url.Parse(raw)
		if err != nil {
			var urlErr *url.Error
			if errors.As(err, &urlErr) {
				err = urlErr.Err
			}
			return nil, fmt.Errorf("debuginfod: invalid ServerURLs[%d]: %w", i, err)
		}
		scheme := strings.ToLower(parsed.Scheme)
		if scheme != "http" && scheme != "https" {
			return nil, fmt.Errorf("debuginfod: server URL %q must use http or https", parsed.Redacted())
		}
		if parsed.Host == "" {
			return nil, fmt.Errorf("debuginfod: server URL %q has no host", parsed.Redacted())
		}
		if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
			return nil, fmt.Errorf("debuginfod: server URL %q must not have a query or fragment", parsed.Redacted())
		}
		parsed.Scheme = scheme
		parsed.Host = strings.ToLower(parsed.Host)
		parsed.Path = strings.TrimRight(parsed.Path, "/")
		normalized := parsed.String()
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, parsed)
	}
	return out, nil
}
