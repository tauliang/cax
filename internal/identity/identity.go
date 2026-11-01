// Package identity defines the gateway-only normalized provider result.
package identity

import "github.com/tauliang/cax/internal/federation"

type Identity struct {
	// SyntheticScenario is a validated signed claim, consumed only by the local synthetic adapter.
	SyntheticScenario string
	Issuer            string
	Subject           string
	Assurance         federation.Assurance
}
