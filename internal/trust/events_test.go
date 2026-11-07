package trust

import (
	"encoding/base64"
	"encoding/json"
	"github.com/tauliang/cax/internal/federation"
	"strings"
	"testing"
	"time"
)

// Accepting any injected key, subject, or lifetime would cross the privacy boundary.
func TestLifecycleVerification(t *testing.T) {
	k, _ := NewKeys()
	other, _ := NewKeys()
	now := time.Now().UTC()
	good := federation.LifecycleInvalidation{Id: strings.Repeat("e", 32), Version: "1.0.0", Issuer: "agency-a", Audience: "cax", ServiceId: "demo-a", Type: "request-changed", OccurredAt: now, ExpiresAt: now.Add(time.Minute), AggregateVersion: 1, SubscriptionHandle: strings.Repeat("h", 43), ConsentGeneration: 1}
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"good", func(m map[string]any) {}}, {"subject", func(m map[string]any) { m["subject"] = "private-canary" }},
		{"audience", func(m map[string]any) { m["audience"] = "agency-b" }}, {"issuer", func(m map[string]any) { m["issuer"] = "agency-b" }},
		{"service", func(m map[string]any) { m["service_id"] = "demo-b" }}, {"future", func(m map[string]any) { m["occurred_at"] = now.Add(time.Second) }},
		{"expired", func(m map[string]any) { m["expires_at"] = now }}, {"long", func(m map[string]any) { m["expires_at"] = now.Add(5*time.Minute + time.Second) }},
		{"missing", func(m map[string]any) { delete(m, "consent_generation") }}, {"null", func(m map[string]any) { m["aggregate_version"] = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := json.Marshal(good)
			var m map[string]any
			json.Unmarshal(b, &m)
			tc.mutate(m)
			token, err := Sign(m, k.Signing, "cax-lifecycle+jws")
			if err != nil {
				t.Fatal(err)
			}
			_, err = VerifyLifecycle(token, &k.Signing.PublicKey, "agency-a", "demo-a", now)
			if (err == nil) != (tc.name == "good") {
				t.Fatalf("verification=%v", err)
			}
		})
	}
	token, _ := Sign(good, other.Signing, "cax-lifecycle+jws")
	if _, err := VerifyLifecycle(token, &k.Signing.PublicKey, "agency-a", "demo-a", now); err == nil {
		t.Fatal("untrusted key")
	}
	if _, err := VerifyLifecycle(strings.Repeat("x", 65537), &k.Signing.PublicKey, "agency-a", "demo-a", now); err == nil {
		t.Fatal("oversize")
	}
	token, _ = Sign(good, k.Signing, "wrong-type")
	if _, err := VerifyLifecycle(token, &k.Signing.PublicKey, "agency-a", "demo-a", now); err == nil {
		t.Fatal("wrong type")
	}
	token, _ = Sign(good, k.Signing, "cax-lifecycle+jws")
	parts := strings.Split(token, ".")
	for _, header := range []string{`{"alg":"HS256","typ":"cax-lifecycle+jws"}`, `{"alg":"none","typ":"cax-lifecycle+jws"}`, `{"alg":"ES256","typ":"cax-lifecycle+jws","jku":"https://attacker.invalid/key"}`} {
		forged := base64.RawURLEncoding.EncodeToString([]byte(header)) + "." + parts[1] + "." + parts[2]
		if _, err := VerifyLifecycle(forged, &k.Signing.PublicKey, "agency-a", "demo-a", now); err == nil {
			t.Fatal("untrusted algorithm/key source accepted")
		}
	}

}
