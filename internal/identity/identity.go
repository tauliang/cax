// Package identity defines the gateway-only normalized provider result.
package identity

import "github.com/tauliang/cax/internal/federation"

type Identity struct {
	Issuer    string
	Subject   string
	Assurance federation.Assurance
}
