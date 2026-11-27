package api

import (
	"os"
	"path/filepath"
	"testing"
)

// routeSourceFiles lists the files that carry the real route table: the
// composition root plus one file per route group. Tests that inspect the wiring
// read these instead of a hand-written replica of the router, which is exactly
// the kind of test that keeps passing while the real router regresses.
func routeSourceFiles(t *testing.T) []string {
	t.Helper()
	extra, err := filepath.Glob("routes_*.go")
	if err != nil {
		t.Fatal(err)
	}
	return append([]string{"router.go"}, extra...)
}

// routeSourceText returns the concatenation of every file above, for canaries
// that only do substring checks.
func routeSourceText(t *testing.T) string {
	t.Helper()
	var out []byte
	for _, name := range routeSourceFiles(t) {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, data...)
		out = append(out, '\n')
	}
	return string(out)
}

// routeSourceFile returns the file that owns one group, so a canary can assert
// on that group without depending on the order files are concatenated in.
func routeSourceFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return string(data)
}
