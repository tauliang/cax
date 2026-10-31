// Package federation defines internal transport contracts. These types must
// never be exposed through the citizen API. Identity is present only inside
// the encrypted AssertionClaims payload handled by gateway and agency.
package federation

import "time"

type Assurance struct {
	IAL            int        `json:"ial"`
	AAL            int        `json:"aal"`
	FAL            int        `json:"fal"`
	Provenance     string     `json:"provenance"`
	MappingVersion string     `json:"mapping_version"`
	AuthTime       *time.Time `json:"auth_time,omitempty"`
}
