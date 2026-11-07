package federation

import (
	"encoding/json"
	"testing"

	"github.com/tauliang/cax/api"
)

func TestActionRequirementRejectsIncompleteSignedMetadata(t *testing.T) {
	for _, raw := range []string{
		`{"version":"1.0.0","action":"launch","accepted_csps":["idme"],"ial":0,"aal":0,"fal":0,"verification_capability":"none"}`,
		`{"version":"1.0.0","action":"launch","accepted_csps":["idme"],"ial":null,"aal":0,"fal":0,"max_auth_age_seconds":0,"verification_capability":"none"}`,
		`{"version":"1.0.0","action":"launch","accepted_csps":["idme"],"ial":0,"aal":0,"fal":0,"max_auth_age_seconds":0,"verification_capability":"none","extra":true}`,
	} {
		var r ActionRequirement
		if json.Unmarshal([]byte(raw), &r) == nil {
			t.Fatalf("accepted malformed requirement: %s", raw)
		}
	}
}

func TestGeneratedActionPolicyContractMatchesRuntime(t *testing.T) {
	validator, err := api.NewInternalValidator()
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"version":"1.0.0","action":"launch","accepted_csps":["idme"],"ial":1,"aal":2,"fal":0,"max_auth_age_seconds":300,"verification_capability":"agency_support"}`)
	if err = validator.Check("ActionPolicyRequirement", raw); err != nil {
		t.Fatal(err)
	}
	var runtime ActionRequirement
	if err = json.Unmarshal(raw, &runtime); err != nil || !runtime.Valid() {
		t.Fatalf("valid requirement: %+v %v", runtime, err)
	}
	generated := ActionPolicyRequirement(runtime)
	encoded, err := json.Marshal(generated)
	if err != nil {
		t.Fatal(err)
	}
	if err = validator.Check("ActionPolicyRequirement", encoded); err != nil {
		t.Fatalf("generated representation violates schema: %v", err)
	}
	if generated.IAL != 1 || generated.AAL != 2 || generated.MaxAuthAgeSeconds != 300 || len(generated.AcceptedCSPs) != 1 {
		t.Fatalf("generated fields lost: %+v", generated)
	}
	for _, raw := range [][]byte{[]byte(`{"version":"1.0.0","action":"launch","accepted_csps":["idme"],"ial":1,"aal":2,"fal":0,"max_auth_age_seconds":300,"verification_capability":"unknown"}`), []byte(`{"version":"1.0.0","action":"launch","accepted_csps":["idme"],"ial":1,"aal":2,"fal":0,"verification_capability":"agency_support"}`)} {
		if validator.Check("ActionPolicyRequirement", raw) == nil {
			t.Fatal("schema accepted malformed policy")
		}
		var rule ActionRequirement
		if json.Unmarshal(raw, &rule) == nil && rule.Valid() {
			t.Fatal("runtime accepted malformed policy")
		}
	}
}

func TestInformationHandoffIsFiniteActionRequirement(t *testing.T) {
	r := ActionRequirement{Version: "1.0.0", Action: "information_handoff", AcceptedCSPs: []string{"logingov"}, VerificationCapability: "none"}
	if !r.Valid() {
		t.Fatal("information handoff rule rejected")
	}
}
