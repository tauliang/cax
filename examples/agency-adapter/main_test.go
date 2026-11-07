package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestExampleRequiresExplicitDisposableConfig(t *testing.T) {
	var out bytes.Buffer
	if run(context.Background(), nil, func(string) string { return "" }, &out) == 0 {
		t.Fatal("missing guard accepted")
	}
}

type cancelWriter struct{ cancel context.CancelFunc }

func (w cancelWriter) Write(b []byte) (int, error) { w.cancel(); return len(b), nil }
func TestExampleStartsAndCleansOwnedProfile(t *testing.T) {
	if os.Getenv("CAX_CONFORMANCE_DATABASE_URL") == "" {
		t.Skip("owned database required")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := filepath.Join(filepath.Dir(os.Getenv("CAX_CONFORMANCE_PGDATA")), "example-"+rand.Text())
	if code := run(ctx, []string{"-root", root}, os.Getenv, cancelWriter{cancel}); code != 0 {
		t.Fatalf("example exit %d", code)
	}
}
