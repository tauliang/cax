package trust

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/tauliang/cax/internal/federation"
)

const assertionType = "cax-assertion+jwt"

type Confirmation struct {
	Thumbprint string `json:"x5t#S256"`
}

// Assertion contains identity claims only inside a gateway-signed, agency-
// encrypted envelope. CAX must treat the entire envelope as opaque.
type Assertion struct {
	SubscriptionLease *SubscriptionLease `json:"subscription_lease,omitempty"`
	jwt.Claims
	CSPID        string               `json:"csp_id"`
	AgencyID     string               `json:"agency_id"`
	ServiceID    string               `json:"service_id"`
	Action       string               `json:"action"`
	Purpose      string               `json:"purpose"`
	Nonce        string               `json:"nonce"`
	SessionID    string               `json:"session_id"`
	Assurance    federation.Assurance `json:"assurance"`
	Confirmation Confirmation         `json:"cnf"`
}

// Expect is the authenticated request scope supplied by the agency, including
// the SHA-256 thumbprint of the actual mTLS peer certificate and a trusted clock.
type Expect struct {
	CSPID                                                                 string
	Issuer, Audience, ServiceID, Action, Purpose, Nonce, CallerThumbprint string
	Now                                                                   time.Time
}

// Seal signs with ES256 and encrypts solely to the destination agency using
// RSA-OAEP-256 and A256GCM. It checks the issuance shape without assuming a clock;
// the gateway must also bound expiry to its authenticated context's lifetime.
func Seal(assertion Assertion, signing *ecdsa.PrivateKey, destination *rsa.PublicKey) (string, error) {
	if err := validateEncryptionPublic(destination); err != nil {
		return "", err
	}
	if err := validateSigningPrivate(signing); err != nil {
		return "", err
	}
	if err := validateAssertionShape(assertion); err != nil {
		return "", err
	}
	inner, err := Sign(assertion, signing, assertionType)
	if err != nil {
		return "", err
	}
	encrypter, err := jose.NewEncrypter(jose.A256GCM, jose.Recipient{Algorithm: jose.RSA_OAEP_256, Key: destination}, (&jose.EncrypterOptions{}).WithType("cax-assertion+jwe").WithContentType("JWT"))
	if err != nil {
		return "", err
	}
	encrypted, err := encrypter.Encrypt([]byte(inner))
	if err != nil {
		return "", err
	}
	token, err := encrypted.CompactSerialize()
	if err != nil {
		return "", err
	}
	if len(token) > maxTokenSize {
		return "", errors.New("trust: encrypted assertion too large")
	}
	return token, nil
}

// Open decrypts, verifies, and validates every request binding. It performs no
// I/O or replay bookkeeping. After success the agency must atomically consume
// the issuer/JTI in a bounded TTL replay store before using these claims.
func Open(token string, decryption *rsa.PrivateKey, issuerSigning *ecdsa.PublicKey, expected Expect) (Assertion, error) {
	if err := validateEncryptionPrivate(decryption); err != nil {
		return Assertion{}, err
	}
	if err := validateSigningPublic(issuerSigning); err != nil {
		return Assertion{}, err
	}
	if expected.Now.IsZero() || expected.Issuer == "" || expected.Audience == "" || expected.ServiceID == "" || expected.Action == "" || expected.Purpose == "" || expected.Nonce == "" || !validThumbprint(expected.CallerThumbprint) {
		return Assertion{}, errors.New("trust: incomplete expected assertion scope")
	}
	if err := compactHeader(token, 5, map[string]string{"alg": "RSA-OAEP-256", "enc": "A256GCM", "typ": "cax-assertion+jwe", "cty": "JWT"}); err != nil {
		return Assertion{}, err
	}
	encrypted, err := jose.ParseEncryptedCompact(token, []jose.KeyAlgorithm{jose.RSA_OAEP_256}, []jose.ContentEncryption{jose.A256GCM})
	if err != nil {
		return Assertion{}, errors.New("trust: malformed encrypted assertion")
	}
	inner, err := encrypted.Decrypt(decryption)
	if err != nil {
		return Assertion{}, errors.New("trust: assertion decryption failed")
	}
	var assertion Assertion
	if err := Verify(string(inner), issuerSigning, assertionType, &assertion); err != nil {
		return Assertion{}, err
	}
	if err := validateAssertionShape(assertion); err != nil {
		return Assertion{}, err
	}
	if expected.CSPID == "" {
		expected.CSPID = "idme"
	}
	if assertion.CSPID != expected.CSPID || assertion.Issuer != expected.Issuer || assertion.Audience[0] != expected.Audience || assertion.ServiceID != expected.ServiceID || assertion.Action != expected.Action || assertion.Purpose != expected.Purpose || assertion.Nonce != expected.Nonce {
		return Assertion{}, errors.New("trust: assertion request scope mismatch")
	}
	if subtle.ConstantTimeCompare([]byte(assertion.Confirmation.Thumbprint), []byte(expected.CallerThumbprint)) != 1 {
		return Assertion{}, errors.New("trust: assertion caller mismatch")
	}
	if expected.Now.Before(assertion.IssuedAt.Time()) || expected.Now.Before(assertion.NotBefore.Time()) || !expected.Now.Before(assertion.Expiry.Time()) {
		return Assertion{}, errors.New("trust: assertion outside validity interval")
	}
	return assertion, nil
}

func validateAssertionShape(a Assertion) error {
	if a.SubscriptionLease != nil && (a.Action != "subscribe" || a.SubscriptionLease.ConsentID == "" || len(a.SubscriptionLease.ConsentID) > 128 || a.SubscriptionLease.Generation < 1 || a.IssuedAt == nil || !a.SubscriptionLease.ExpiresAt.After(a.IssuedAt.Time()) || a.SubscriptionLease.ExpiresAt.After(a.IssuedAt.Time().Add(15*time.Minute))) {
		return errors.New("trust: invalid subscription lease")
	}

	if a.Issuer == "" || a.Subject == "" || a.ID == "" || a.SessionID == "" || (a.CSPID != "idme" && a.CSPID != "logingov" && a.CSPID != "synthetic") || a.AgencyID == "" || len(a.Audience) != 1 || a.Audience[0] != a.AgencyID || a.ServiceID == "" || a.Action == "" || a.Purpose == "" || a.Nonce == "" || !validThumbprint(a.Confirmation.Thumbprint) {
		return errors.New("trust: incomplete assertion claims")
	}
	if a.IssuedAt == nil || a.NotBefore == nil || a.Expiry == nil || int64(*a.IssuedAt) <= 0 || int64(*a.NotBefore) <= 0 || int64(*a.Expiry) <= 0 {
		return errors.New("trust: missing assertion validity")
	}
	iat, nbf, exp := a.IssuedAt.Time(), a.NotBefore.Time(), a.Expiry.Time()
	if nbf.Before(iat) || !exp.After(nbf) || !exp.After(iat) || exp.After(iat.Add(60*time.Second)) {
		return errors.New("trust: invalid assertion validity interval")
	}
	return nil
}

func validThumbprint(value string) bool {
	if len(value) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(decoded) == 32
}
