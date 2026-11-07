package contracts

import "testing"

func TestVersionedRequestStatesAreFinite(t *testing.T) {
	for _, v := range []AccessRequestV2State{AccessRequestV2StatePending, AccessRequestV2StateInformationRequired, AccessRequestV2StateApproved, AccessRequestV2StateDenied, AccessRequestV2StateCancelled} {
		if !v.Valid() {
			t.Fatalf("valid state %q rejected", v)
		}
	}
	for _, v := range []AccessRequestV2State{"", "suspended", "unknown"} {
		if v.Valid() {
			t.Fatalf("invalid state %q accepted", v)
		}
	}
	if !ActionRequirementAction("information_handoff").Valid() || !ActionRequirementPrerequisites("information_handoff").Valid() {
		t.Fatal("signed information action absent from generated contract")
	}
}

func TestGrantNextActionsAreFinite(t *testing.T) {
	for _, v := range []ServiceStatusGrantNextAction{GrantWaitForActivation, GrantRequestAccess, GrantContactAgency} {
		if !v.Valid() {
			t.Fatal(v)
		}
	}
	if ServiceStatusGrantNextAction("private_history").Valid() {
		t.Fatal("private action accepted")
	}
}
