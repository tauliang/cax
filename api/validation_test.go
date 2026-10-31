package api

import (
	"strings"
	"testing"
)

func TestBoundaryValidationRejectsUntrustedPayloads(t *testing.T) {
	v, err := NewValidator()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, schema, body string
		valid              bool
	}{
		{"safe error", "APIError", `{"code":"unavailable","message":"Please retry."}`, true},
		{"identity injection", "APIError", `{"code":"x","message":"x","sub":"private"}`, false},
		{"missing field", "APIError", `{"code":"x"}`, false},
		{"unknown contract", "Unknown", `{}`, false},
		{"malformed", "APIError", `{`, false},
		{"two documents", "APIError", `{} {}`, false},
		{"oversized", "APIError", strings.Repeat(" ", 65537), false},
		{"wrong type", "APIError", `[]`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := v.Check(tt.schema, []byte(tt.body))
			if (err == nil) != tt.valid {
				t.Fatalf("valid=%v, error=%v", tt.valid, err)
			}
		})
	}
}

func TestInternalBoundaryRejectsCallerSuppliedIdentity(t *testing.T) {
	v, err := NewInternalValidator()
	if err != nil {
		t.Fatal(err)
	}
	valid := `{"context_handle":"abcdefghijklmnopqrstuvwxyz0123456789","agency_id":"agency-a","service_id":"retirement","action":"status","purpose":"status","nonce":"abcdefghijklmnopqrstuvwxyz0123456789","consent_manifest":"signed"}`
	if err := v.Check("AssertionRequest", []byte(valid)); err != nil {
		t.Fatal(err)
	}
	withSubject := strings.TrimSuffix(valid, "}") + `,"sub":"forged"}`
	if err := v.Check("AssertionRequest", []byte(withSubject)); err == nil {
		t.Fatal("caller-selected subject accepted")
	}
}
