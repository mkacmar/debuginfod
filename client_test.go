package debuginfod

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.kacmar.sk/debuginfod/key"
)

// mustNewClient constructs a Client or fails the test.
func mustNewClient(t *testing.T, opts Options) *Client {
	t.Helper()
	client, err := NewClient(opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

func TestClient_Fetch(t *testing.T) {
	t.Run("fetches each artifact kind", func(t *testing.T) {
		cases := []struct {
			name string
			path string
			body string
			key  key.Key
		}{
			{
				name: "debuginfo",
				path: "/buildid/" + testBuildID + "/debuginfo",
				body: "fake debug info",
				key:  key.DebugInfo(testBuildID),
			},
			{
				name: "executable",
				path: "/buildid/" + testBuildID + "/executable",
				body: "fake executable",
				key:  key.Executable(testBuildID),
			},
			{
				name: "source",
				path: "/buildid/" + testBuildID + "/source/usr/src/main.c",
				body: "int main() { return 0; }",
				key:  key.Source(testBuildID, "/usr/src/main.c"),
			},
			{
				name: "section",
				path: "/buildid/" + testBuildID + "/section/.text",
				body: "section data",
				key:  key.Section(testBuildID, ".text"),
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != tc.path {
						http.NotFound(w, r)
						return
					}
					fmt.Fprint(w, tc.body)
				}))
				defer srv.Close()

				client := mustNewClient(t, Options{ServerURLs: []string{srv.URL}})

				rc, err := client.Fetch(context.Background(), tc.key)
				if err != nil {
					t.Fatal(err)
				}
				if got := readAndClose(t, rc); string(got) != tc.body {
					t.Errorf("got %q, want %q", got, tc.body)
				}
			})
		}
	})

	t.Run("exposes metadata", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-DEBUGINFOD-FILE", "libc.so.6")
			w.Header().Set("X-DEBUGINFOD-SIZE", "42")
			_, _ = w.Write([]byte("data"))
		}))
		defer srv.Close()

		client := mustNewClient(t, Options{ServerURLs: []string{srv.URL}})

		resp, err := client.Fetch(context.Background(), testKey)
		if err != nil {
			t.Fatal(err)
		}
		want := Metadata{File: "libc.so.6", Size: 42}
		if !reflect.DeepEqual(resp.Meta, want) {
			t.Errorf("Meta = %+v, want %+v", resp.Meta, want)
		}
		if got := readAndClose(t, resp); string(got) != "data" {
			t.Errorf("body = %q, want %q", got, "data")
		}
	})

	t.Run("lowercases build ID", func(t *testing.T) {
		var gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			_, _ = w.Write([]byte("data"))
		}))
		defer srv.Close()

		client := mustNewClient(t, Options{ServerURLs: []string{srv.URL}})

		rc, err := client.Fetch(context.Background(), key.DebugInfo(strings.ToUpper(testBuildID)))
		if err != nil {
			t.Fatal(err)
		}
		readAndClose(t, rc)

		if gotPath != "/buildid/"+testBuildID+"/debuginfo" {
			t.Errorf("expected lowercase path, got %q", gotPath)
		}
	})

	t.Run("rejects invalid key", func(t *testing.T) {
		client := mustNewClient(t, Options{ServerURLs: []string{"http://localhost"}})
		ctx := context.Background()

		cases := []struct {
			name string
			k    key.Key
		}{
			{"empty build ID", key.DebugInfo("")},
			{"empty source path", key.Source(testBuildID, "")},
			{"empty section name", key.Section(testBuildID, "")},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := client.Fetch(ctx, tc.k); err == nil {
					t.Error("expected validation error")
				}
			})
		}
	})

	t.Run("aborts on context timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer srv.Close()

		client := mustNewClient(t, Options{ServerURLs: []string{srv.URL}})

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		_, err := client.Fetch(ctx, testKey)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want %v", err, context.DeadlineExceeded)
		}
		if errors.Is(err, ErrNotFound) {
			t.Errorf("err = %v, must not wrap %v", err, ErrNotFound)
		}
	})

	t.Run("retries each server independently", func(t *testing.T) {
		notFoundSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}))
		defer notFoundSrv.Close()

		var attempts atomic.Int32
		transientSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) == 1 {
				http.Error(w, "try again", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(testPayload)
		}))
		defer transientSrv.Close()

		noBackoff := func(int) time.Duration { return 0 }
		client := mustNewClient(t, Options{
			ServerURLs: []string{notFoundSrv.URL, transientSrv.URL},
			HTTP: HTTPOptions{
				MaxRetries: 2,
				Backoff:    noBackoff,
			},
		})

		rc, err := client.Fetch(context.Background(), testKey)
		if err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		if got := readAndClose(t, rc); !bytes.Equal(got, testPayload) {
			t.Errorf("body = %q, want %q", got, testPayload)
		}
		if got := attempts.Load(); got < 2 {
			t.Errorf("transient server attempts = %d, want >= 2", got)
		}
	})

	t.Run("returns not found when every server reports it missing", func(t *testing.T) {
		var hits atomic.Int32
		var urls []string
		for _, code := range []int{http.StatusNotFound, http.StatusGone} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(code)
			}))
			defer srv.Close()
			urls = append(urls, srv.URL)
		}
		noBackoff := func(int) time.Duration { return 0 }
		client := mustNewClient(t, Options{
			ServerURLs: urls,
			HTTP: HTTPOptions{
				MaxRetries: 2,
				Backoff:    noBackoff,
			},
		})

		_, err := client.Fetch(context.Background(), testKey)
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("err = %v, want %v", err, ErrNotFound)
		}
		if errors.Is(err, ErrInconclusive) {
			t.Errorf("err = %v, must not wrap ErrInconclusive", err)
		}
		if got := hits.Load(); got != 2 {
			t.Errorf("requests = %d, want 2", got)
		}
	})

	t.Run("does not retry permanent statuses", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()
		noBackoff := func(int) time.Duration { return 0 }
		client := mustNewClient(t, Options{
			ServerURLs: []string{srv.URL},
			HTTP: HTTPOptions{
				MaxRetries: 2,
				Backoff:    noBackoff,
			},
		})

		_, err := client.Fetch(context.Background(), testKey)
		if !errors.Is(err, ErrInconclusive) {
			t.Errorf("err = %v, want %v", err, ErrInconclusive)
		}
		if got := hits.Load(); got != 1 {
			t.Errorf("requests = %d, want 1", got)
		}
	})

	t.Run("returns inconclusive on mixed statuses", func(t *testing.T) {
		cases := []struct {
			name  string
			codes []int
		}{
			{"404_and_400", []int{404, 400}},
			{"404_and_401", []int{404, 401}},
			{"404_and_403", []int{404, 403}},
			{"404_and_503", []int{404, 503}},
			{"410_and_403", []int{410, 403}},
			{"410_and_503", []int{410, 503}},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var urls []string
				for _, code := range tc.codes {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						w.WriteHeader(code)
					}))
					defer srv.Close()
					urls = append(urls, srv.URL)
				}
				noBackoff := func(int) time.Duration { return 0 }
				client := mustNewClient(t, Options{
					ServerURLs: urls,
					HTTP: HTTPOptions{
						MaxRetries: 1,
						Backoff:    noBackoff,
					},
				})

				_, err := client.Fetch(context.Background(), testKey)
				if !errors.Is(err, ErrInconclusive) {
					t.Fatalf("err = %v, want %v", err, ErrInconclusive)
				}
				if errors.Is(err, ErrNotFound) {
					t.Errorf("err = %v, must not wrap %v", err, ErrNotFound)
				}
				if want := fmt.Sprint(tc.codes[1]); !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, expected to mention %s", err, want)
				}
			})
		}
	})
}
