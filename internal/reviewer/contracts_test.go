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
