package federation

import "testing"

func TestProviderContinuationRequiresVersionTwoRule(t *testing.T) {
	r := ActionRequirement{Version: "2.0.0", Action: "launch", AcceptedCSPs: []string{"logingov"}, AAL: 2, VerificationCapability: "provider_continuation"}
	if !r.Valid() {
		t.Fatal("explicit v2 continuation rule rejected")
	}
	r.Version = "1.0.0"
	if r.Valid() {
		t.Fatal("legacy rule silently upgraded")
	}
}
