package logingov

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestClaimReportOnlyAfterValidatedLogin(t *testing.T) {
	p, cfg := newFixture(t)
	p.claims = map[string]any{
		"sub":                  "private-subject-canary",
		"jti":                  "private-token-id-canary",
		"auth_time":            1700000000,
		"amr":                  []string{"private-factor-canary"},
		"private-claim-canary": "private-value-canary",
	}
	var observed []ClaimReport
	cfg.ObserveClaims = func(report ClaimReport) { observed = append(observed, report) }
	client, err := New(context.Background(), cfg, p.clientKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Complete(context.Background(), "code", "wrong-nonce", ""); err == nil || len(observed) != 0 {
		t.Fatal("rejected token emitted evidence")
	}
	if _, err := client.Complete(context.Background(), "code", "nonce", ""); err != nil {
		t.Fatal(err)
	}
	if len(observed) != 1 {
		t.Fatal("validated login did not emit one report")
	}
	r := observed[0]
	for name, want := range map[string]string{"sub": "string", "aud": "string", "jti": "string", "iat": "number", "auth_time": "number", "amr": "array", "at_hash": "absent"} {
		if r.ClaimTypes[name] != want {
			t.Errorf("%s: want %s, got %s", name, want, r.ClaimTypes[name])
		}
	}
	if r.AssuranceMapped || r.FreshnessMapped {
		t.Fatal("basic authentication invented assurance or freshness")
	}
	encoded, err := json.Marshal(r)
	if err != nil || strings.Contains(string(encoded), "private-") || strings.Contains(string(encoded), "1700000000") || strings.Contains(string(encoded), "discard@") || strings.Contains(string(encoded), "\"email\"") {
		t.Fatal("report exposed a provider value or a claim outside the allowlist")
	}
}
