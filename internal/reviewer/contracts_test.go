package reviewer

import "testing"

func TestReviewDetailContractHasOnlyBoundedSyntheticValues(t *testing.T) {
	for _, v := range []ReviewDetailPrompt{ReviewDetailPromptEmpty, ReviewDetailPromptConfirmSyntheticEligibility} {
		if !v.Valid() {
			t.Fatalf("prompt rejected: %q", v)
		}
	}
	if ReviewDetailPrompt("free text").Valid() {
		t.Fatal("arbitrary prompt accepted")
	}
	for _, v := range []ReviewDetailResponse{ReviewDetailResponseEmpty, ReviewDetailResponseYes, ReviewDetailResponseNo} {
		if !v.Valid() {
			t.Fatalf("answer rejected: %q", v)
		}
	}
	if ReviewDetailResponse("attachment").Valid() {
		t.Fatal("arbitrary answer accepted")
	}
	for _, v := range []ReviewDetailState{ReviewDetailStatePending, ReviewDetailStateInformationRequired, ReviewDetailStateApproved, ReviewDetailStateDenied, ReviewDetailStateCancelled} {
		if !v.Valid() {
			t.Fatalf("state rejected: %q", v)
		}
	}
	if ReviewDetailState("unknown").Valid() {
		t.Fatal("unknown state accepted")
	}
}

func TestGrantReviewActionsAndStatesAreFinite(t *testing.T) {
	for _, v := range []string{"suspend", "resume", "revoke", "keep"} {
		if !ReviewedGrantActions(v).Valid() || !ReviewGrantJSONBodyDecision(v).Valid() {
			t.Fatal(v)
		}
	}
	if ReviewedGrantActions("extend").Valid() || ReviewGrantJSONBodyDecision("approve").Valid() {
		t.Fatal("unapproved extension action accepted")
	}
	for _, v := range []string{"due", "keep", "revoke", "expired"} {
		if !ReviewedGrantReviewState(v).Valid() {
			t.Fatal(v)
		}
	}
	if ReviewedGrantReviewState("pending").Valid() {
		t.Fatal("unbounded review state")
	}
	for _, v := range []string{"unconnected", "active", "suspended", "revoked", "expired", "denied"} {
		if !ReviewedGrantState(v).Valid() {
			t.Fatal(v)
		}
	}
	if ReviewedGrantState("renewed").Valid() {
		t.Fatal("unknown grant state")
	}
}
