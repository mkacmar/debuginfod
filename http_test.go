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

// staticServer starts an httptest server that responds to every request with body.
// The server is closed automatically when the test ends.
func staticServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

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

func TestUpstream_Fetch(t *testing.T) {
	t.Run("returns body", func(t *testing.T) {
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
	})

	t.Run("parses metadata", func(t *testing.T) {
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
	})

	t.Run("ignores malformed metadata", func(t *testing.T) {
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
	})

	t.Run("sends user agent", func(t *testing.T) {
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
	})

	t.Run("maps status to error", func(t *testing.T) {
		cases := []struct {
			code      int
			wantIs    error
			wantNotIs error
		}{
			{400, errPermanent, errAbsent},
			{404, errAbsent, nil},
			{405, errPermanent, errAbsent},
			{410, errAbsent, nil},
			{401, errPermanent, errAbsent},
			{403, errPermanent, errAbsent},
			{408, nil, errPermanent},
			{429, nil, errPermanent},
			{204, errPermanent, errAbsent},
			{301, errPermanent, errAbsent},
			{500, nil, errPermanent},
			{502, nil, errPermanent},
			{503, nil, errPermanent},
			{504, nil, errPermanent},
		}

		for _, tc := range cases {
			t.Run(fmt.Sprintf("%d %s", tc.code, http.StatusText(tc.code)), func(t *testing.T) {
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
					t.Errorf("status %d: err = %v, want %v", tc.code, err, tc.wantIs)
				}
				if tc.wantNotIs != nil && errors.Is(err, tc.wantNotIs) {
					t.Errorf("status %d: err = %v, must not wrap %v", tc.code, err, tc.wantNotIs)
				}
			})
		}
	})

	t.Run("does not report network error as not found", func(t *testing.T) {
		src := newTestUpstream(t, unreachableURL(t))
		_, _, err := src.Fetch(context.Background(), testKey)
		if err == nil {
			t.Fatal("expected error from unreachable server")
		}
		if errors.Is(err, errAbsent) {
			t.Errorf("network failure must not be reported as absent: %v", err)
		}
	})

	t.Run("redacts password in errors", func(t *testing.T) {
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
	})

	t.Run("propagates context cancellation", func(t *testing.T) {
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

		if err := <-errCh; !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want %v", err, context.Canceled)
		}
	})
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
		{"debuginfo", key.DebugInfo(testBuildID), "/buildid/" + testBuildID + "/debuginfo"},
		{"executable", key.Executable(testBuildID), "/buildid/" + testBuildID + "/executable"},
		{"source", key.Source(testBuildID, "/usr/src/main.c"), "/buildid/" + testBuildID + "/source/usr/src/main.c"},
		{"source keeps slashes", key.Source(testBuildID, "/a/b/c.c"), "/buildid/" + testBuildID + "/source/a/b/c.c"},
		{"source escapes segment", key.Source(testBuildID, "/dir with space/x.c"), "/buildid/" + testBuildID + "/source/dir%20with%20space/x.c"},
		{"source escapes percent", key.Source(testBuildID, "/a/100%foo.c"), "/buildid/" + testBuildID + "/source/a/100%25foo.c"},
		{"section", key.Section(testBuildID, ".text"), "/buildid/" + testBuildID + "/section/.text"},
		{"section escapes slash", key.Section(testBuildID, ".rela/.text"), "/buildid/" + testBuildID + "/section/.rela%2F.text"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildURLPath(tc.key); got != tc.want {
				t.Errorf("buildURLPath() = %q, want %q", got, tc.want)
			}
		})
	}
}
