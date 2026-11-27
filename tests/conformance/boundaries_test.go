package conformance

import (
	"context"
	"encoding/json"
	"github.com/tauliang/cax/internal/transport"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExternalRequiredCapabilityAndControlDenials(t *testing.T) {
	if os.Getenv("CAX_CONFORMANCE_DATABASE_URL") == "" {
		t.Skip("owned fixture required")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan Config, 1)
	done := make(chan error, 1)
	root := filepath.Join(filepath.Dir(os.Getenv("CAX_CONFORMANCE_PGDATA")), "boundaries-"+token())
	go func() {
		done <- Serve(ctx, root, os.Getenv("CAX_CONFORMANCE_DATABASE_URL"), "reference", func(c Config) { ready <- c })
	}()
	var c Config
	select {
	case c = <-ready:
	case e := <-done:
		t.Fatal(e)
	case <-time.After(10 * time.Second):
		t.Fatal("host timeout")
	}
	defer func() {
		cancel()
		if e := <-done; e != nil {
			t.Error(e)
		}
	}()
	c.Required = append(c.Required, "future-required")
	report := Run(ctx, c)
	if report.Passed {
		t.Fatal("required unsupported falsely passed")
	}
	found := false
	for _, test := range report.Cases {
		if test.Name == "capability/unknown-required" && test.Status == "unsupported" && test.Required {
			found = true
		}
	}
	if !found {
		t.Fatal("missing explicit unsupported")
	}
	c.Required = Required
	c.Optional = []string{"future-optional"}
	report = Run(ctx, c)
	if !report.Passed {
		t.Fatalf("optional unsupported failed: %+v", report)
	}
	op, e := transport.LoadIdentity(c.PKI, "operator")
	if e != nil {
		t.Fatal(e)
	}
	client := op.Client(c.Agency)
	defer client.CloseIdleConnections()
	r := &runner{ctx: ctx, c: c, operator: client}
	for _, in := range []any{Control{Operation: "unknown"}, Control{Operation: "business-offset", Seconds: -1}, Control{Operation: "business-offset", Seconds: 86401}, Control{Operation: "gateway-key"}, map[string]any{"operation": "restore", "extra": true}} {
		b, _ := json.Marshal(in)
		code, _, e := r.raw(client, "POST", c.ControlURL+"/control", b, true)
		if e != nil || code != 400 {
			t.Fatalf("invalid control not rejected: %d", code)
		}
	}
	for _, tc := range []struct {
		method, path string
		want         int
	}{{"GET", "/control", 404}, {"POST", "/missing", 404}} {
		code, _, e := r.raw(client, tc.method, c.ControlURL+tc.path, []byte(`{}`), true)
		if e != nil || code != tc.want {
			t.Fatal("unknown control route accepted")
		}
	}
	code, _, e := r.raw(client, "POST", c.ControlURL+"/control", []byte(`{"operation":"restore"}`), false)
	if e != nil || code != 403 {
		t.Fatal("missing control token accepted")
	}
	bad := c
	bad.PKI = "/nonexistent"
	if Run(ctx, bad).Passed {
		t.Fatal("missing PKI passed")
	}
	bad = c
	bad.GatewayKeys = "/nonexistent"
	if Run(ctx, bad).Passed {
		t.Fatal("missing gateway keys passed")
	}
	bad = c
	bad.Version = "2"
	if Run(ctx, bad).Passed {
		t.Fatal("unknown config version passed")
	}
	// A trusted endpoint that returns an error must not earn conformance.
	bad = c
	bad.Endpoint = bad.ControlURL
	if Run(ctx, bad).Passed {
		t.Fatal("non-adapter endpoint passed")
	}
}

func TestLoopbackBoundaryRejectsExternalAndAmbiguousURLs(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1:1", "https://example.com:443", "https://user@127.0.0.1:1", "https://127.0.0.1:1/path", "https://127.0.0.1:1?q=x", "https://127.0.0.1:1#x", "https://127.0.0.1", "%"} {
		if localEndpoint(raw) {
			t.Fatal("unsafe URL accepted")
		}
	}
	if !localEndpoint("https://127.0.0.1:1234") {
		t.Fatal("loopback rejected")
	}
}

func TestExistingProfileUsesAssignedAgency(t *testing.T) {
	if os.Getenv("CAX_CONFORMANCE_DATABASE_URL") == "" {
		t.Skip("owned fixture required")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan Config, 1)
	done := make(chan error, 1)
	root := filepath.Join(filepath.Dir(os.Getenv("CAX_CONFORMANCE_PGDATA")), "health-"+token())
	go func() {
		done <- Serve(ctx, root, os.Getenv("CAX_CONFORMANCE_DATABASE_URL"), "health", func(c Config) { ready <- c })
	}()
	c := <-ready
	cancel()
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if c.Agency != "agency-b" || c.Service != "health" {
		t.Fatal("health did not retain its assigned agency identity")
	}
}
