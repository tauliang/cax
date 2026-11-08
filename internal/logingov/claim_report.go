package logingov

import (
	"encoding/json"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/tauliang/cax/internal/federation"
)

// ClaimReport contains only allowlisted JSON types and CAX mapping outcomes.
type ClaimReport struct {
	ClaimTypes      map[string]string `json:"claim_types"`
	AssuranceMapped bool              `json:"assurance_mapped"`
	FreshnessMapped bool              `json:"freshness_mapped"`
}

func summarizeClaims(token *oidc.IDToken, assurance federation.Assurance) (ClaimReport, error) {
	var claims map[string]json.RawMessage
	if err := token.Claims(&claims); err != nil {
		return ClaimReport{}, err
	}
	names := [...]string{"iss", "sub", "aud", "acr", "at_hash", "c_hash", "exp", "iat", "jti", "nbf", "nonce", "azp", "auth_time", "amr", "ial", "aal", "fal", "verified_at"}
	types := make(map[string]string, len(names))
	for _, name := range names {
		types[name] = claimType(claims[name])
	}
	return ClaimReport{
		ClaimTypes:      types,
		AssuranceMapped: assurance.IAL != 0 || assurance.AAL != 0 || assurance.FAL != 0,
		FreshnessMapped: assurance.AuthTime != nil,
	}, nil
}

func claimType(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "absent"
	}
	switch raw[0] {
	case '"':
		return "string"
	case '[':
		return "array"
	case '{':
		return "object"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	default:
		return "number"
	}
}
