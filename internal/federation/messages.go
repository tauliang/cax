package federation

import "time"

const GatewayIssuer = "urn:cax:gateway"
const PortalAudience = "cax"

type LoginRequest struct {
	State     string `json:"state"`
	Binding   string `json:"binding"`
	ReturnURL string `json:"return_url"`
}
type LoginStart struct {
	Transaction string `json:"transaction"`
}
type RedeemRequest struct {
	Code    string `json:"code"`
	State   string `json:"state"`
	Binding string `json:"binding"`
}
type GatewaySession struct {
	ContextHandle string    `json:"context_handle"`
	ExpiresAt     time.Time `json:"expires_at"`
	Assurance     Assurance `json:"assurance"`
}
type ContextRequest struct {
	ContextHandle string `json:"context_handle"`
}
type AgencySessionRequest struct {
	SessionID string `json:"session_id"`
}
type ContextStatus struct {
	Active bool `json:"active"`
}

type ConsentManifest struct {
	ContextHandle string    `json:"context_handle"`
	AgencyID      string    `json:"agency_id"`
	ServiceID     string    `json:"service_id"`
	Action        string    `json:"action"`
	Purpose       string    `json:"purpose"`
	ConsentID     string    `json:"consent_id"`
	Generation    uint64    `json:"generation"`
	IssuedAt      time.Time `json:"issued_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// Response is a signed, correlated, identity-free agency reply. Data contains
// JSON encoded as base64 in the signed envelope, as defined in internal.yaml.
type Response struct {
	Issuer    string    `json:"iss"`
	Audience  string    `json:"aud"`
	Nonce     string    `json:"nonce"`
	ServiceID string    `json:"service_id"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Data      []byte    `json:"data"`
}

type LaunchResult struct {
	Intent    string    `json:"intent"`
	ExpiresAt time.Time `json:"expires_at"`
}
