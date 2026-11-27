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
	proof := federation.Assurance{IAL: 2, AAL: 2, FAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &fresh, VerifiedAt: &fresh}
	p, err := newPolicy(context.Background(), Options{PolicyVersion: "test-v1", MinIAL: 2, MinAAL: 2, MinFAL: 2, MaxAuthAge: 5 * time.Minute, AllowSyntheticEvidence: true})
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
		{"missing verified timestamp", "alice", "launch", "active", federation.Assurance{IAL: 2, AAL: 2, FAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &fresh}, time.Time{}, contracts.EffectAssuranceRequired, "assurance_required"},
		{"unknown mapping", "alice", "launch", "active", federation.Assurance{IAL: 2, AAL: 2, FAL: 2, Provenance: "synthetic:fixture", MappingVersion: "unknown", AuthTime: &fresh, VerifiedAt: &fresh}, time.Time{}, contracts.EffectAssuranceRequired, "assurance_required"},
		{"requested only", "alice", "launch", "active", federation.Assurance{IAL: 2, AAL: 2, FAL: 2, Provenance: "requested-acr", MappingVersion: "v1", AuthTime: &fresh}, time.Time{}, contracts.EffectAssuranceRequired, "assurance_required"},
		{"stale", "alice", "launch", "active", federation.Assurance{IAL: 2, AAL: 2, FAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &stale, VerifiedAt: &fresh}, time.Time{}, contracts.EffectAssuranceRequired, "assurance_required"},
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

func TestActionSpecificAssurance(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	opts := Options{CSPID: "logingov", ActionRequirements: []federation.ActionRequirement{{Version: "1.0.0", Action: "launch", AcceptedCSPs: []string{"logingov"}, AAL: 2, VerificationCapability: "agency_support"}}}
	p, err := newPolicy(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		action string
		want   contracts.Effect
	}{{"view_status", contracts.EffectAllow}, {"launch", contracts.EffectAssuranceRequired}, {"view_resource", contracts.EffectAssuranceRequired}} {
		got, err := p.evaluate(context.Background(), policyInput{Subject: "alice", ServiceID: "a", Resource: "a", Action: tc.action, Grant: "active", Now: now})
		if err != nil || got.Effect != tc.want {
			t.Fatalf("%s: got %+v %v, want %s", tc.action, got, err, tc.want)
		}
	}
}

func TestActionRequirementsRejectUnknownAndUnacceptedProviders(t *testing.T) {
	now := time.Now().UTC()
	rule := federation.ActionRequirement{Version: "1.0.0", Action: "launch", AcceptedCSPs: []string{"idme"}, VerificationCapability: "none"}
	p, err := newPolicy(context.Background(), Options{CSPID: "logingov", ActionRequirements: []federation.ActionRequirement{rule}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.evaluate(context.Background(), policyInput{Subject: "alice", ServiceID: "a", Resource: "a", Action: "launch", Grant: "active", Now: now})
	if err != nil || got.Effect != contracts.EffectAssuranceRequired {
		t.Fatalf("unaccepted provider: %+v %v", got, err)
	}
	rule.VerificationCapability = "unknown"
	if _, err = newPolicy(context.Background(), Options{CSPID: "logingov", ActionRequirements: []federation.ActionRequirement{rule}}); err != ErrUnavailable {
		t.Fatalf("unknown verification capability accepted: %v", err)
	}
}

func TestFreshnessBoundaryAndVerifiedProvenance(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	auth := now.Add(-5 * time.Minute)
	verified := auth.Add(time.Second)
	p, err := newPolicy(context.Background(), Options{MinAAL: 2, MaxAuthAge: 5 * time.Minute, AllowSyntheticEvidence: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		at    time.Time
		proof federation.Assurance
		want  contracts.Effect
	}{
		{"before", now.Add(-time.Nanosecond), federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &auth, VerifiedAt: &verified}, contracts.EffectAllow},
		{"at", now, federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &auth, VerifiedAt: &verified}, contracts.EffectAssuranceRequired},
		{"after", now.Add(time.Nanosecond), federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &auth, VerifiedAt: &verified}, contracts.EffectAssuranceRequired},
		{"future verification", now.Add(-time.Minute), federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &auth, VerifiedAt: &now}, contracts.EffectAssuranceRequired},
		{"auth after verification", now.Add(-time.Minute), federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &verified, VerifiedAt: &auth}, contracts.EffectAssuranceRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := p.evaluate(context.Background(), policyInput{Subject: "alice", ServiceID: "a", Resource: "a", Action: "launch", Grant: "active", Proof: tc.proof, Now: tc.at})
			if err != nil || got.Effect != tc.want {
				t.Fatalf("got %+v %v, want %s", got, err, tc.want)
			}
		})
	}
}
