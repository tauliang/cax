package agency

import (
	"context"
	"github.com/tauliang/cax/internal/contracts"
	"github.com/tauliang/cax/internal/federation"
	"testing"
	"time"
)

// Evidence is orthogonal to agency authority. Continuation state is never a
// policy input: only its successfully validated return can replace evidence.
func TestSyntheticGrantEvidenceMatrix(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-time.Second)
	stale := now.Add(-2 * time.Minute)
	p, err := newPolicy(context.Background(), Options{CSPID: "synthetic", AllowSyntheticEvidence: true, ActionRequirements: []federation.ActionRequirement{{Version: "2.0.0", Action: "launch", AcceptedCSPs: []string{"synthetic"}, AAL: 2, MaxAuthAgeSeconds: 60, VerificationCapability: "provider_continuation"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, grant := range []string{"active", "pending", "denied", "revoked", "suspended", "expired", "scheduled", "unconnected"} {
		for _, scenario := range []string{"unknown", "insufficient", "stale", "sufficient"} {
			t.Run(grant+"/"+scenario, func(t *testing.T) {
				proof := federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &fresh, VerifiedAt: &now}
				switch scenario {
				case "unknown":
					proof.MappingVersion = "unknown"
				case "insufficient":
					proof.AAL = 1
				case "stale":
					proof.AuthTime = &stale
				}
				d, e := p.evaluate(context.Background(), policyInput{Subject: "person-a", ServiceID: "demo", Resource: "demo", Action: "launch", Grant: grant, Proof: proof, Now: now})
				if e != nil {
					t.Fatal(e)
				}
				sufficient := scenario == "sufficient"
				if sufficient {
					want := contracts.EffectDeny
					if grant == "active" {
						want = contracts.EffectAllow
					}
					if d.Effect != want {
						t.Fatalf("grant authority changed: %+v", d)
					}
				} else if d.Effect != contracts.EffectAssuranceRequired {
					t.Fatalf("bad evidence accepted: %+v", d)
				}
			})
		}
	}
}

func TestSyntheticStrongEvidenceCannotChangePersistedAgencyAuthority(t *testing.T) {
	now := time.Now()
	proof := federation.Assurance{AAL: 2, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", AuthTime: &now, VerifiedAt: &now}
	rule := federation.ActionRequirement{Version: "2.0.0", Action: "launch", AcceptedCSPs: []string{"synthetic"}, AAL: 2, MaxAuthAgeSeconds: 60, VerificationCapability: "provider_continuation"}
	st := store(t, "synthetic-policy", Options{CSPID: "synthetic", AllowSyntheticEvidence: true, ActionRequirements: []federation.ActionRequirement{rule}})
	for _, state := range []string{"denied", "revoked", "suspended", "expired", "pending"} {
		t.Run(state, func(t *testing.T) {
			initial := state
			if state == "pending" {
				initial = "unconnected"
			}
			subject := "synthetic-" + state
			if err := st.Enroll(context.Background(), subject, initial); err != nil {
				t.Fatal(err)
			}
			if state == "pending" {
				if _, err := st.CreateRequest(context.Background(), subject, "synthetic-request"); err != nil {
					t.Fatal(err)
				}
			}
			before, err := st.Inspect(context.Background(), subject)
			if err != nil {
				t.Fatal(err)
			}
			decision, err := st.Authorize(context.Background(), subject, "launch", proof)
			if err != nil || decision.Effect != contracts.EffectDeny {
				t.Fatalf("authority bypass: %+v %v", decision, err)
			}
			after, err := st.Inspect(context.Background(), subject)
			if err != nil || after.Grant.State != before.Grant.State || after.Grant.Version != before.Grant.Version || len(after.Requests) != len(before.Requests) {
				t.Fatal("proof altered agency rights")
			}
			if state == "pending" && after.Requests[0].State != "pending" {
				t.Fatal("pending request changed")
			}
		})
	}
}
