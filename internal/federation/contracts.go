// Package federation defines internal transport contracts. These types must
// never be exposed through the citizen API. Identity is present only inside
// the encrypted AssertionClaims payload handled by gateway and agency.
package federation

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"
)

type Assurance struct {
	IAL            int        `json:"ial"`
	AAL            int        `json:"aal"`
	FAL            int        `json:"fal"`
	Provenance     string     `json:"provenance"`
	MappingVersion string     `json:"mapping_version"`
	AuthTime       *time.Time `json:"auth_time,omitempty"`
	VerifiedAt     *time.Time `json:"verified_at,omitempty"`
}

// ActionRequirement is signed agency policy, never a claim from a caller.
// MaxAuthAgeSeconds is evaluated against the security clock and returned auth_time.
type ActionRequirement ActionPolicyRequirement

// Valid rejects unknown policy values before any policy can be evaluated.
func (r ActionRequirement) Valid() bool {
	if (r.Version != "1.0.0" && r.Version != "2.0.0") || (r.Action != "view_status" && r.Action != "request_access" && r.Action != "cancel_request" && r.Action != "launch" && r.Action != "information_handoff") || len(r.AcceptedCSPs) < 1 || len(r.AcceptedCSPs) > 2 || r.IAL < 0 || r.IAL > 3 || r.AAL < 0 || r.AAL > 3 || r.FAL < 0 || r.FAL > 3 || r.MaxAuthAgeSeconds < 0 || r.MaxAuthAgeSeconds > 86400 || (r.VerificationCapability != "none" && r.VerificationCapability != "agency_support" && !(r.Version == "2.0.0" && r.VerificationCapability == "provider_continuation")) {
		return false
	}
	seen := map[string]bool{}
	for _, csp := range r.AcceptedCSPs {
		if (csp != "idme" && csp != "logingov" && csp != "synthetic") || seen[csp] {
			return false
		}
		seen[csp] = true
	}
	if (r.IAL > 0 || r.AAL > 0 || r.FAL > 0 || r.MaxAuthAgeSeconds > 0) && r.VerificationCapability == "none" {
		return false
	}
	return true
}

// UnmarshalJSON requires every signed policy field, including explicit zeroes.
func (r *ActionRequirement) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return errors.New("invalid action requirement")
	}
	for _, key := range []string{"version", "action", "accepted_csps", "ial", "aal", "fal", "max_auth_age_seconds", "verification_capability"} {
		value, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return errors.New("missing action requirement field")
		}
	}
	type plain ActionRequirement
	var value plain
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	*r = ActionRequirement(value)
	return nil
}
