package debuginfod

import (
	"io"
	"testing"

	"go.kacmar.sk/debuginfod/key"
)

const testBuildID = "cafebabedeadbeef0123456789abcdef00112233"

var (
	testKey     = key.DebugInfo(testBuildID)
	testPayload = []byte("payload")
)

// readAndClose drains rc, closes it, and returns the bytes read.
// Read or close errors fail the test.
func readAndClose(t *testing.T, rc io.ReadCloser) []byte {
	t.Helper()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("close body: %v", err)
	}
	return data
}
