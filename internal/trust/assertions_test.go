package trust

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/tauliang/cax/internal/federation"
)

func validAssertion() (Assertion, Expect) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	thumb := Thumbprint(&x509.Certificate{Raw: []byte("caller-certificate")})
	assertion := Assertion{
		Claims: jwt.Claims{Issuer: "urn:cax:gateway", Subject: "v1.opaque-subject", Audience: jwt.Audience{"agency-a"}, IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(now.Add(time.Minute)), ID: "unique-jti"},
		CSPID:  "idme", AgencyID: "agency-a", ServiceID: "demo-a", Action: "status", Purpose: "service-status", Nonce: "request-nonce", SessionID: "agency-session", Confirmation: Confirmation{Thumbprint: thumb},
		Assurance: federation.Assurance{IAL: 1, AAL: 1, Provenance: "synthetic:fixture", MappingVersion: "synthetic-validated-v1", VerifiedAt: &now},
	}
	expected := Expect{Issuer: "urn:cax:gateway", Audience: "agency-a", ServiceID: "demo-a", Action: "status", Purpose: "service-status", Nonce: "request-nonce", CallerThumbprint: thumb, Now: now}
	return assertion, expected
}

func TestAssertionIsSignedEncryptedAndBoundToDestination(t *testing.T) {
	gateway := testKeys(t)
	agencyA := testKeys(t)
	agencyB := testKeys(t)
	cax := testKeys(t)
	a, expected := validAssertion()
	token, err := Seal(a, gateway.Signing, &agencyA.Encryption.PublicKey)
	must(t, err)
	if strings.Contains(token, a.Subject) {
		t.Fatal("subject exposed in ciphertext")
	}
	got, err := Open(token, agencyA.Encryption, &gateway.Signing.PublicKey, expected)
	must(t, err)
	if got.Subject != a.Subject || got.SessionID != a.SessionID || got.Assurance.Provenance != "synthetic:fixture" || got.Assurance.MappingVersion != "synthetic-validated-v1" || got.Assurance.VerifiedAt == nil || !got.Assurance.VerifiedAt.Equal(*a.Assurance.VerifiedAt) {
		t.Fatal("assertion claims changed")
	}
	// Replay handling belongs to the agency's bounded TTL store, not this pure validator.
	_, err = Open(token, agencyA.Encryption, &gateway.Signing.PublicKey, expected)
	must(t, err)
	for _, wrong := range []*rsa.PrivateKey{agencyB.Encryption, cax.Encryption} {
		if _, err := Open(token, wrong, &gateway.Signing.PublicKey, expected); err == nil {
			t.Fatal("another party decrypted the agency assertion")
		}
	}
	b := a
	b.AgencyID = "agency-b"
	b.Audience = jwt.Audience{"agency-b"}
	b.ServiceID = "demo-b"
	b.Subject = "v1.other-agency-subject"
	b.SessionID = "other-agency-session"
	tokenB, err := Seal(b, gateway.Signing, &agencyB.Encryption.PublicKey)
	must(t, err)
	expectedB := expected
	expectedB.Audience = "agency-b"
	expectedB.ServiceID = "demo-b"
	_, err = Open(tokenB, agencyB.Encryption, &gateway.Signing.PublicKey, expectedB)
	must(t, err)
	if _, err := Open(tokenB, agencyA.Encryption, &gateway.Signing.PublicKey, expectedB); err == nil {
		t.Fatal("agency A decrypted agency B's assertion")
	}
	if _, err := Open(token, agencyA.Encryption, &cax.Signing.PublicKey, expected); err == nil {
		t.Fatal("accepted wrong signing key")
	}
	parts := strings.Split(token, ".")
	// Modify the decoded bytes so the change cannot collide with random ciphertext.
	ciphertext, err := base64.RawURLEncoding.DecodeString(parts[3])
	must(t, err)
	ciphertext[0] ^= 1
	parts[3] = base64.RawURLEncoding.EncodeToString(ciphertext)
	if _, err := Open(strings.Join(parts, "."), agencyA.Encryption, &gateway.Signing.PublicKey, expected); err == nil {
		t.Fatal("accepted tampered ciphertext")
	}
}

func TestOpenRejectsUntrustedClaimSubstitutions(t *testing.T) {
	keys := testKeys(t)
	cases := []struct {
		name   string
		mutate func(*Assertion)
	}{
		{"issuer", func(a *Assertion) { a.Issuer = "urn:attacker" }},
		{"subject", func(a *Assertion) { a.Subject = "" }},
		{"CSP", func(a *Assertion) { a.CSPID = "other" }},
		{"agency", func(a *Assertion) { a.AgencyID = "agency-b" }},
		{"empty agency", func(a *Assertion) { a.AgencyID = "" }},
		{"audience", func(a *Assertion) { a.Audience = jwt.Audience{"agency-b"} }},
		{"multiple audiences", func(a *Assertion) { a.Audience = jwt.Audience{"agency-a", "agency-b"} }},
		{"missing audience", func(a *Assertion) { a.Audience = nil }},
		{"service", func(a *Assertion) { a.ServiceID = "demo-b" }},
		{"action", func(a *Assertion) { a.Action = "launch" }},
		{"purpose", func(a *Assertion) { a.Purpose = "transaction" }},
		{"nonce", func(a *Assertion) { a.Nonce = "different-nonce" }},
		{"session", func(a *Assertion) { a.SessionID = "" }},
		{"JTI", func(a *Assertion) { a.ID = "" }},
		{"confirmation", func(a *Assertion) {
			a.Confirmation.Thumbprint = Thumbprint(&x509.Certificate{Raw: []byte("other-certificate")})
		}},
		{"empty confirmation", func(a *Assertion) { a.Confirmation.Thumbprint = "" }},
		{"malformed confirmation", func(a *Assertion) { a.Confirmation.Thumbprint = "abc" }},
		{"missing expiry", func(a *Assertion) { a.Expiry = nil }},
		{"missing issued-at", func(a *Assertion) { a.IssuedAt = nil }},
		{"missing not-before", func(a *Assertion) { a.NotBefore = nil }},
		{"expired", func(a *Assertion) { a.Expiry = jwt.NewNumericDate(a.IssuedAt.Time()) }},
		{"future issued-at", func(a *Assertion) { a.IssuedAt = jwt.NewNumericDate(a.IssuedAt.Time().Add(time.Second)) }},
		{"future not-before", func(a *Assertion) { a.NotBefore = jwt.NewNumericDate(a.NotBefore.Time().Add(time.Second)) }},
		{"not-before before issued-at", func(a *Assertion) { a.NotBefore = jwt.NewNumericDate(a.IssuedAt.Time().Add(-time.Second)) }},
		{"overlong validity", func(a *Assertion) { a.Expiry = jwt.NewNumericDate(a.IssuedAt.Time().Add(61 * time.Second)) }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			a, expected := validAssertion()
			tt.mutate(&a)
			token := sealUnchecked(t, a, keys.Signing, &keys.Encryption.PublicKey)
			if _, err := Open(token, keys.Encryption, &keys.Signing.PublicKey, expected); err == nil {
				t.Fatal("accepted substituted claim")
			}
		})
	}
}

func TestOpenRequiresAllExpectedBindingsAndExactExpiryBoundary(t *testing.T) {
	keys := testKeys(t)
	a, expected := validAssertion()
	token, err := Seal(a, keys.Signing, &keys.Encryption.PublicKey)
	must(t, err)
	for _, name := range []string{"issuer", "audience", "service", "action", "purpose", "nonce", "caller", "time"} {
		t.Run(name, func(t *testing.T) {
			e := expected
			switch name {
			case "issuer":
				e.Issuer = ""
			case "audience":
				e.Audience = ""
			case "service":
				e.ServiceID = ""
			case "action":
				e.Action = ""
			case "purpose":
				e.Purpose = ""
			case "nonce":
				e.Nonce = ""
			case "caller":
				e.CallerThumbprint = ""
			case "time":
				e.Now = time.Time{}
			}
			if _, err := Open(token, keys.Encryption, &keys.Signing.PublicKey, e); err == nil {
				t.Fatal("accepted missing expected binding")
			}
		})
	}
	expected.Now = a.Expiry.Time()
	if _, err := Open(token, keys.Encryption, &keys.Signing.PublicKey, expected); err == nil {
		t.Fatal("accepted token at exclusive expiry boundary")
	}
	expected.Now = a.IssuedAt.Time().Add(-time.Second)
	if _, err := Open(token, keys.Encryption, &keys.Signing.PublicKey, expected); err == nil {
		t.Fatal("accepted token before issuance")
	}
}

func TestOpenRejectsEncryptionAndNestedTypeConfusion(t *testing.T) {
	keys := testKeys(t)
	a, expected := validAssertion()
	inner := rawSigned(t, a, keys.Signing, "cax-assertion+jwt")
	cases := []struct {
		name              string
		alg               jose.KeyAlgorithm
		enc               jose.ContentEncryption
		typ, cty, payload string
	}{
		{"wrong key algorithm", jose.RSA_OAEP, jose.A256GCM, "cax-assertion+jwe", "JWT", inner},
		{"wrong content encryption", jose.RSA_OAEP_256, jose.A128GCM, "cax-assertion+jwe", "JWT", inner},
		{"wrong outer type", jose.RSA_OAEP_256, jose.A256GCM, "JWT", "JWT", inner},
		{"wrong content type", jose.RSA_OAEP_256, jose.A256GCM, "cax-assertion+jwe", "json", inner},
		{"wrong inner type", jose.RSA_OAEP_256, jose.A256GCM, "cax-assertion+jwe", "JWT", rawSigned(t, a, keys.Signing, "cax-consent+jwt")},
		{"unsigned inner JSON", jose.RSA_OAEP_256, jose.A256GCM, "cax-assertion+jwe", "JWT", `{"sub":"attacker"}`},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			encrypter, err := jose.NewEncrypter(tt.enc, jose.Recipient{Algorithm: tt.alg, Key: &keys.Encryption.PublicKey}, (&jose.EncrypterOptions{}).WithType(jose.ContentType(tt.typ)).WithContentType(jose.ContentType(tt.cty)))
			must(t, err)
			encrypted, err := encrypter.Encrypt([]byte(tt.payload))
			must(t, err)
			token, err := encrypted.CompactSerialize()
			must(t, err)
			if _, err := Open(token, keys.Encryption, &keys.Signing.PublicKey, expected); err == nil {
				t.Fatal("accepted confused encryption envelope")
			}
		})
	}
}

func TestAssertionRejectsInvalidKeysAndMalformedTokens(t *testing.T) {
	keys := testKeys(t)
	a, expected := validAssertion()
	weak, err := rsa.GenerateKey(rand.Reader, 1024)
	must(t, err)
	for _, key := range []*rsa.PublicKey{nil, &weak.PublicKey, {}} {
		if _, err := Seal(a, keys.Signing, key); err == nil {
			t.Fatal("accepted weak destination key")
		}
	}
	if _, err := Seal(a, nil, &keys.Encryption.PublicKey); err == nil {
		t.Fatal("accepted nil signer")
	}
	a.Subject = ""
	if _, err := Seal(a, keys.Signing, &keys.Encryption.PublicKey); err == nil {
		t.Fatal("issued assertion with empty subject")
	}
	for _, key := range []*rsa.PrivateKey{nil, weak, {}} {
		if _, err := Open("invalid", key, &keys.Signing.PublicKey, expected); err == nil {
			t.Fatal("accepted unsafe decryption key")
		}
	}
	other, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	must(t, err)
	for _, key := range []*ecdsa.PublicKey{nil, &other.PublicKey, {}} {
		if _, err := Open("invalid", keys.Encryption, key, expected); err == nil {
			t.Fatal("accepted unsafe issuer key")
		}
	}
	for _, token := range []string{"", "not-jwe", "a.b.c.d.e", strings.Repeat("x", 65537)} {
		if _, err := Open(token, keys.Encryption, &keys.Signing.PublicKey, expected); err == nil {
			t.Fatal("accepted malformed envelope")
		}
	}
}

func sealUnchecked(t *testing.T, a Assertion, signing *ecdsa.PrivateKey, destination *rsa.PublicKey) string {
	t.Helper()
	inner := rawSigned(t, a, signing, "cax-assertion+jwt")
	encrypter, err := jose.NewEncrypter(jose.A256GCM, jose.Recipient{Algorithm: jose.RSA_OAEP_256, Key: destination}, (&jose.EncrypterOptions{}).WithType("cax-assertion+jwe").WithContentType("JWT"))
	must(t, err)
	encrypted, err := encrypter.Encrypt([]byte(inner))
	must(t, err)
	token, err := encrypted.CompactSerialize()
	must(t, err)
	return token
}
