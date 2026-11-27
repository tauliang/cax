package api

import (
	"encoding/json"
	"testing"
)

func TestStatusContractRejectsUnknownAndIdentityFields(t *testing.T) {
	doc, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	ref := doc.Components.Schemas["ServiceStatus"]
	if ref == nil {
		t.Fatal("ServiceStatus contract is not implemented")
	}
	valid := `{"service_id":"retirement","state":"active","effect":"allow","allowed_actions":["launch"],"reason_code":"ACTIVE_GRANT","policy_version":"v1","decision_ref":"opaque","checked_at":"2026-10-31T18:00:00Z","valid_until":"2026-10-31T18:02:00Z"}`
	var value map[string]any
	if err := json.Unmarshal([]byte(valid), &value); err != nil {
		t.Fatal(err)
	}
	if err := ref.Value.VisitJSON(value); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"sub", "uuid", "id_token", "email", "agency_subject"} {
		value[field] = "private"
		if err := ref.Value.VisitJSON(value); err == nil {
			t.Fatalf("identity field %s accepted", field)
		}
		delete(value, field)
	}
	value["state"] = "unexpected"
	if err := ref.Value.VisitJSON(value); err == nil {
		t.Fatal("unknown state accepted")
	}
	value["state"] = "unavailable"
	value["effect"] = "indeterminate"
	if err := ref.Value.VisitJSON(value); err != nil {
		t.Fatal(err)
	}
	delete(value, "service_id")
	if err := ref.Value.VisitJSON(value); err == nil {
		t.Fatal("missing service ID accepted")
	}
}

func TestPublicAPISpecIsValid(t *testing.T) {
	if err := Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestFourServiceConsentContract(t *testing.T) {
	doc, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	schema := doc.Components.Schemas["ConsentInput"].Value
	value := map[string]any{"service_ids": []any{"retirement", "health", "fafsa", "irs-tax"}, "purpose": "status"}
	if err := schema.VisitJSON(value); err != nil {
		t.Fatalf("four independently selected services rejected: %v", err)
	}
	value["service_ids"] = []any{"retirement", "health", "fafsa", "irs-tax", "extra"}
	if err := schema.VisitJSON(value); err == nil {
		t.Fatal("unbounded consent accepted")
	}
}
