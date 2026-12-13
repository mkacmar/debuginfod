package debuginfod

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"go.kacmar.sk/debuginfod/key"
)

func newTestUpstream(t *testing.T, serverURL string) *upstream {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	return &upstream{
		serverURL:  parsed,
		httpClient: http.DefaultClient,
		userAgent:  "test-agent",
	}
}

func TestUpstream_SuccessReturnsBody(t *testing.T) {
	body := "the bytes"
	srv := staticServer(t, body)

	src := newTestUpstream(t, srv.URL)
	rc, _, err := src.Fetch(context.Background(), testKey)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := readAndClose(t, rc); string(got) != body {
		t.Errorf("body = %q, want %q", got, body)
	}
}

func TestUpstream_ParsesMetadataHeaders(t *testing.T) {
	imaHex := "deadbeef"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-DEBUGINFOD-SIZE", "12345")
		w.Header().Set("X-DEBUGINFOD-FILE", "/usr/lib/debug/ls.debug")
		w.Header().Set("X-DEBUGINFOD-ARCHIVE", "/path/coreutils.rpm")
		w.Header().Set("X-DEBUGINFOD-IMASIGNATURE", imaHex)
		fmt.Fprint(w, "body")
	}))
	defer srv.Close()

	src := newTestUpstream(t, srv.URL)
	rc, meta, err := src.Fetch(context.Background(), testKey)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	readAndClose(t, rc)

	if meta.Size != 12345 {
		t.Errorf("Size = %d, want 12345", meta.Size)
	}
	if meta.File != "/usr/lib/debug/ls.debug" {
		t.Errorf("File = %q, want /usr/lib/debug/ls.debug", meta.File)
	}
	if meta.Archive != "/path/coreutils.rpm" {
		t.Errorf("Archive = %q, want /path/coreutils.rpm", meta.Archive)
	}
	if got := hex.EncodeToString(meta.IMASignature); got != imaHex {
		t.Errorf("IMASignature = %q, want %q", got, imaHex)
	}
}

func TestUpstream_MetadataBestEffort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-DEBUGINFOD-SIZE", "not-a-number")
		w.Header().Set("X-DEBUGINFOD-IMASIGNATURE", "zzzz")
		fmt.Fprint(w, "body")
	}))
	defer srv.Close()

	src := newTestUpstream(t, srv.URL)
	rc, meta, err := src.Fetch(context.Background(), testKey)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	readAndClose(t, rc)

	if meta.Size != 0 || meta.File != "" || meta.Archive != "" || meta.IMASignature != nil {
		t.Errorf("malformed/absent headers should yield zero Metadata, got %+v", meta)
	}
}

func TestUpstream_SendsUserAgent(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	src := newTestUpstream(t, srv.URL)
	src.userAgent = "my-agent/1.0"
	rc, _, err := src.Fetch(context.Background(), testKey)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	rc.Close()

	if gotUA != "my-agent/1.0" {
		t.Errorf("User-Agent = %q, want %q", gotUA, "my-agent/1.0")
	}
}

// TestUpstream_StatusMapping asserts how upstream translates upstream status codes into errors.
// 404/410 produce errAbsent, 5xx/408/429 produce retryable errors, any other status produces errPermanent.
func TestUpstream_StatusMapping(t *testing.T) {
	cases := []struct {
		name      string
		code      int
		wantIs    error
		wantNotIs error
	}{
		{"400_BadRequest", 400, errPermanent, errAbsent},
		{"404_NotFound", 404, errAbsent, nil},
		{"405_MethodNotAllowed", 405, errPermanent, errAbsent},
		{"410_Gone", 410, errAbsent, nil},
		{"401_Unauthorized", 401, errPermanent, errAbsent},
		{"403_Forbidden", 403, errPermanent, errAbsent},
		{"408_RequestTimeout", 408, nil, errPermanent},
		{"429_TooManyRequests", 429, nil, errPermanent},
		{"204_NoContent", 204, errPermanent, errAbsent},
		{"301_MovedPermanently", 301, errPermanent, errAbsent},
		{"500_InternalServerError", 500, nil, errPermanent},
		{"502_BadGateway", 502, nil, errPermanent},
		{"503_ServiceUnavailable", 503, nil, errPermanent},
		{"504_GatewayTimeout", 504, nil, errPermanent},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
			}))
			defer srv.Close()

			src := newTestUpstream(t, srv.URL)
			_, _, err := src.Fetch(context.Background(), testKey)
			if err == nil {
				t.Fatalf("status %d: expected error", tc.code)
			}
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
				t.Errorf("status %d: err = %v, want errors.Is(_, %v)", tc.code, err, tc.wantIs)
			}
			if tc.wantNotIs != nil && errors.Is(err, tc.wantNotIs) {
				t.Errorf("status %d: err = %v, must not wrap %v", tc.code, err, tc.wantNotIs)
			}
		})
	}
}

func TestUpstream_NetworkErrorIsNotAbsent(t *testing.T) {
	src := newTestUpstream(t, unreachableURL(t))
	_, _, err := src.Fetch(context.Background(), testKey)
	if err == nil {
		t.Fatal("expected error from unreachable server")
	}
	if errors.Is(err, errAbsent) {
		t.Errorf("network failure must not be reported as absent: %v", err)
	}
}

func TestUpstream_RedactsPasswordInErrors(t *testing.T) {
	var gotUser, gotPass string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, _ = r.BasicAuth()
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	src := newTestUpstream(t, "http://user:secret@"+srv.Listener.Addr().String())
	_, _, err := src.Fetch(context.Background(), testKey)
	if err == nil {
		t.Fatal("expected error from server returning 500")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error must not contain password: %v", err)
	}
	if gotUser != "user" || gotPass != "secret" {
		t.Errorf("basic auth = %q/%q, want user/secret", gotUser, gotPass)
	}
}

func TestUpstream_PropagatesContextCancellation(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	src := newTestUpstream(t, srv.URL)

	errCh := make(chan error, 1)
	go func() {
		_, _, err := src.Fetch(ctx, testKey)
		errCh <- err
	}()

	<-started
	cancel()

	if err := <-errCh; err == nil {
		t.Error("expected error after context cancellation")
	}
}

// unreachableURL returns a URL to a server that has been closed.
// Any TCP dial against it fails immediately, exercising the transport-error path.
func unreachableURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	return url
}

func TestBuildURLPath(t *testing.T) {
	cases := []struct {
		name string
		key  key.Key
		want string
	}{
		{"DebugInfo", key.DebugInfo(testBuildID), "/buildid/" + testBuildID + "/debuginfo"},
		{"Executable", key.Executable(testBuildID), "/buildid/" + testBuildID + "/executable"},
		{"Source", key.Source(testBuildID, "/usr/src/main.c"), "/buildid/" + testBuildID + "/source/usr/src/main.c"},
		{"SourcePreservesSlashes", key.Source(testBuildID, "/a/b/c.c"), "/buildid/" + testBuildID + "/source/a/b/c.c"},
		{"SourceEscapesSegment", key.Source(testBuildID, "/dir with space/x.c"), "/buildid/" + testBuildID + "/source/dir%20with%20space/x.c"},
		{"SourceEscapesPercent", key.Source(testBuildID, "/a/100%foo.c"), "/buildid/" + testBuildID + "/source/a/100%25foo.c"},
		{"Section", key.Section(testBuildID, ".text"), "/buildid/" + testBuildID + "/section/.text"},
		{"SectionEscapesSlash", key.Section(testBuildID, ".rela/.text"), "/buildid/" + testBuildID + "/section/.rela%2F.text"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildURLPath(tc.key); got != tc.want {
				t.Errorf("buildURLPath() = %q, want %q", got, tc.want)
			}
		})
	}
}
