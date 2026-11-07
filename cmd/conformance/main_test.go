package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"github.com/tauliang/cax/tests/conformance"
	"os"
	"path/filepath"
	"testing"
)

func TestCLIRejectsMissingAndUnknownConfig(t *testing.T) {
	for _, args := range [][]string{nil, {"-unknown"}, {"-config", "/nonexistent"}, {"-matrix", "/tmp/x", "-config", "x"}, {"extra"}} {
		var out bytes.Buffer
		if run(context.Background(), args, func(string) string { return "" }, &out) == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestCLIMatrixRunsOwnedProfilesAndReports(t *testing.T) {
	if os.Getenv("CAX_CONFORMANCE_DATABASE_URL") == "" {
		t.Skip("owned database required")
	}
	root := filepath.Join(filepath.Dir(os.Getenv("CAX_CONFORMANCE_PGDATA")), "cli-"+rand.Text())
	var out bytes.Buffer
	if code := run(context.Background(), []string{"-matrix", root}, os.Getenv, &out); code != 0 {
		t.Fatalf("matrix exit %d: %s", code, out.String())
	}
	var reports []conformance.Report
	if json.Unmarshal(out.Bytes(), &reports) != nil || len(reports) != 7 {
		t.Fatal("missing sanitized report")
	}
}
