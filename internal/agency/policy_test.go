package agency

import (
	"context"
	"testing"
	"time"

	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
)

// Removing current-grant, action, or assurance enforcement must fail this table.
func TestPolicyCurrentGrantAndAssurance(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Minute)
	stale := now.Add(-time.Hour)
	proof := federation.Assurance{IAL: 2, AAL: 2, FAL: 2, Provenance: "verified-idme-sandbox", MappingVersion: "v1", AuthTime: &fresh}
	p, err := newPolicy(context.Background(), Options{PolicyVersion: "test-v1", MinIAL: 2, MinAAL: 2, MinFAL: 2, MaxAuthAge: 5 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, subject, action, grant string
		proof                        federation.Assurance
		expires                      time.Time
		effect                       contracts.Effect
		reason                       string
	}{
		{"active", "alice", "launch", "active", proof, time.Time{}, contracts.EffectAllow, "grant_active"},
		{"revoked", "alice", "launch", "revoked", proof, time.Time{}, contracts.EffectDeny, "grant_revoked"},
		{"suspended", "alice", "view_resource", "suspended", proof, time.Time{}, contracts.EffectDeny, "grant_suspended"},
		{"denied", "alice", "status", "denied", proof, time.Time{}, contracts.EffectDeny, "request_denied"},
		{"expired", "alice", "launch", "active", proof, now.Add(-time.Second), contracts.EffectDeny, "grant_expired"},
		{"pending", "alice", "status", "pending", proof, time.Time{}, contracts.EffectActionRequired, "request_pending"},
		{"unconnected", "alice", "status", "unconnected", proof, time.Time{}, contracts.EffectActionRequired, "request_access"},
		{"request without grant", "alice", "request_access", "unconnected", proof, time.Time{}, contracts.EffectAllow, "request_permitted"},
		{"read after revoke", "alice", "read_request", "revoked", proof, time.Time{}, contracts.EffectAllow, "owner_operation"},
		{"cancel after suspend", "alice", "cancel_request", "suspended", proof, time.Time{}, contracts.EffectAllow, "owner_operation"},
		{"logout", "alice", "logout", "unconnected", proof, time.Time{}, contracts.EffectAllow, "owner_operation"},
		{"missing principal", "", "status", "active", proof, time.Time{}, contracts.EffectDeny, "principal_required"},
		{"unsupported action", "alice", "approve", "active", proof, time.Time{}, contracts.EffectDeny, "unsupported_action"},
		{"missing evidence", "alice", "launch", "active", federation.Assurance{}, time.Time{}, contracts.EffectAssuranceRequired, "assurance_required"},
		{"unknown stronger level", "alice", "launch", "active", federation.Assurance{IAL: 9, AAL: 9, FAL: 9, Provenance: "unknown", MappingVersion: "v1", AuthTime: &fresh}, time.Time{}, contracts.EffectAssuranceRequired, "assurance_required"},
		{"stale", "alice", "launch", "active", federation.Assurance{IAL: 2, AAL: 2, FAL: 2, Provenance: "verified", MappingVersion: "v1", AuthTime: &stale}, time.Time{}, contracts.EffectAssuranceRequired, "assurance_required"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := p.evaluate(context.Background(), policyInput{Subject: tt.subject, ServiceID: "demo-a", Resource: "demo-a", Action: tt.action, Grant: tt.grant, Proof: tt.proof, Now: now, GrantExpires: tt.expires})
			if err != nil {
				t.Fatal(err)
			}
			if got.Effect != tt.effect || got.Reason != tt.reason {
				t.Fatalf("effect=%s reason=%s; want %s %s", got.Effect, got.Reason, tt.effect, tt.reason)
			}
		})
	}
}

// A policy producing free-form internal evidence must never become a display DTO.
func TestPolicyRejectsInvalidOrUnsanitizedResults(t *testing.T) {
	for _, module := range []string{
		`package agency
 decision := {"effect":"allow","reason":"private case 123 reviewer note"}`,
		`package agency
 decision := {"effect":"allow","reason":"grant_active","subject":"private"}`,
		`package agency
 decision := {"effect":"invented","reason":"grant_active"}`,
		`package agency
 decision := true`,
		`package agency
 unrelated := true`,
	} {
		p, err := newPolicy(context.Background(), Options{PolicyModule: module})
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.evaluate(context.Background(), policyInput{Subject: "alice", Action: "launch", ServiceID: "a", Resource: "a", Grant: "active", Now: time.Now()})
		if err != ErrUnavailable {
			t.Fatalf("unsafe result accepted: %v for %s", err, module)
		}
	}
}

func TestPolicyConfigurationAndResourceBoundaries(t *testing.T) {
	for _, opts := range []Options{{MinIAL: -1}, {MinAAL: 4}, {MinFAL: 9}, {MaxAuthAge: -time.Second}, {PolicyModule: "invalid rego"}} {
		if _, err := newPolicy(context.Background(), opts); err != ErrUnavailable {
			t.Fatalf("invalid config accepted: %+v %v", opts, err)
		}
	}
	p, err := newPolicy(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := p.evaluate(context.Background(), policyInput{Subject: "alice", ServiceID: "a", Resource: "b", Action: "launch", Grant: "active", Now: time.Now()})
	if err != nil || d.Effect != "deny" || d.Reason != "wrong_resource" {
		t.Fatalf("resource substitution: %+v %v", d, err)
	}
	d, err = p.evaluate(context.Background(), policyInput{Subject: "alice", ServiceID: "a", Resource: "a", Action: "launch", Grant: "unconnected", Now: time.Now()})
	if err != nil || d.Effect != "deny" || d.Reason != "grant_required" {
		t.Fatalf("missing grant: %+v %v", d, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = p.evaluate(ctx, policyInput{}); err != ErrUnavailable {
		t.Fatalf("cancelled policy evaluation: %v", err)
	}
}
