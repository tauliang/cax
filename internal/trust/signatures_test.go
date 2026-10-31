package trust

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/go-jose/go-jose/v4"
)

func TestSignAndVerifyProtectTypedPayload(t *testing.T) {
	keys := testKeys(t)
	value := map[string]string{"session": "opaque", "nonce": "n"}
	token, err := Sign(value, keys.Signing, "cax-consent+jwt")
	must(t, err)
	var got map[string]string
	must(t, Verify(token, &keys.Signing.PublicKey, "cax-consent+jwt", &got))
	if got["session"] != "opaque" || got["nonce"] != "n" {
		t.Fatalf("payload changed: %v", got)
	}
	if err := Verify(token, &keys.Signing.PublicKey, "cax-config+jwt", &got); err == nil {
		t.Fatal("accepted different document type")
	}
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	if err := Verify(token, &other.PublicKey, "cax-consent+jwt", &got); err == nil {
		t.Fatal("accepted different issuer key")
	}
	parts := strings.Split(token, ".")
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(`{"session":"attacker"}`))
	if err := Verify(strings.Join(parts, "."), &keys.Signing.PublicKey, "cax-consent+jwt", &got); err == nil {
		t.Fatal("accepted tampered payload")
	}
}

func TestVerifyRejectsAlgorithmTypeAndRemoteKeyConfusion(t *testing.T) {
	keys := testKeys(t)
	value := []byte(`{"ok":true}`)
	tests := []struct {
		name    string
		alg     jose.SignatureAlgorithm
		key     any
		options *jose.SignerOptions
	}{
		{"HS256", jose.HS256, []byte(strings.Repeat("x", 32)), (&jose.SignerOptions{}).WithType("cax-consent+jwt")},
		{"missing type", jose.ES256, keys.Signing, nil},
		{"wrong type", jose.ES256, keys.Signing, (&jose.SignerOptions{}).WithType("JWT")},
		{"remote JWKS URL", jose.ES256, keys.Signing, (&jose.SignerOptions{}).WithType("cax-consent+jwt").WithHeader("jku", "https://attacker.example/jwks")},
		{"remote certificate URL", jose.ES256, keys.Signing, (&jose.SignerOptions{}).WithType("cax-consent+jwt").WithHeader("x5u", "https://attacker.example/cert")},
		{"embedded JWK", jose.ES256, keys.Signing, &jose.SignerOptions{EmbedJWK: true, ExtraHeaders: map[jose.HeaderKey]any{jose.HeaderType: "cax-consent+jwt"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signer, err := jose.NewSigner(jose.SigningKey{Algorithm: tt.alg, Key: tt.key}, tt.options)
			must(t, err)
			signed, err := signer.Sign(value)
			must(t, err)
			token, err := signed.CompactSerialize()
			must(t, err)
			var got any
			if err := Verify(token, &keys.Signing.PublicKey, "cax-consent+jwt", &got); err == nil {
				t.Fatal("accepted confused token")
			}
		})
	}
}

func TestSigningRejectsInvalidKeysMalformedAndOversizedInputs(t *testing.T) {
	keys := testKeys(t)
	other, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	must(t, err)
	for _, key := range []*ecdsa.PrivateKey{nil, other, {}} {
		if _, err := Sign(map[string]bool{"ok": true}, key, "doc+jwt"); err == nil {
			t.Fatal("accepted unsafe signing key")
		}
	}
	if _, err := Sign(make(chan int), keys.Signing, "doc+jwt"); err == nil {
		t.Fatal("accepted unencodable value")
	}
	if _, err := Sign(strings.Repeat("x", 65536), keys.Signing, "doc+jwt"); err == nil {
		t.Fatal("produced oversized token")
	}
	for _, typ := range []string{"", "bad\nheader", strings.Repeat("a", 129)} {
		if _, err := Sign(map[string]bool{"ok": true}, keys.Signing, typ); err == nil {
			t.Fatal("accepted unsafe type")
		}
	}
	for _, token := range []string{"", "not-a-jwt", "e30.e30.invalid", "!!!!.e30.abc", strings.Repeat("a", 65537), `{"payload":"e30","signatures":[]}`} {
		var got any
		if err := Verify(token, &keys.Signing.PublicKey, "doc+jwt", &got); err == nil {
			t.Fatal("accepted malformed token")
		}
	}
	token, err := Sign(map[string]bool{"ok": true}, keys.Signing, "doc+jwt")
	must(t, err)
	var got any
	for _, key := range []*ecdsa.PublicKey{nil, &other.PublicKey, {}} {
		if err := Verify(token, key, "doc+jwt", &got); err == nil {
			t.Fatal("accepted unsafe verification key")
		}
	}
	if err := Verify(token, &keys.Signing.PublicKey, "doc+jwt", nil); err == nil {
		t.Fatal("accepted nil destination")
	}
	var wrong string
	if err := Verify(token, &keys.Signing.PublicKey, "doc+jwt", &wrong); err == nil {
		t.Fatal("accepted mismatched payload schema")
	}
}

func TestCertificateThumbprintUsesRawDERAndURLBase64(t *testing.T) {
	cert := &x509.Certificate{Raw: []byte("certificate DER")}
	sum := sha256.Sum256(cert.Raw)
	if got := Thumbprint(cert); got != base64.RawURLEncoding.EncodeToString(sum[:]) || strings.Contains(got, "=") {
		t.Fatal("incorrect certificate thumbprint")
	}
	if Thumbprint(nil) != "" || Thumbprint(&x509.Certificate{}) != "" {
		t.Fatal("empty certificate must not bind a caller")
	}
}

func rawSigned(t *testing.T, value any, signing *ecdsa.PrivateKey, typ string) string {
	t.Helper()
	payload, err := json.Marshal(value)
	must(t, err)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: signing}, (&jose.SignerOptions{}).WithType(jose.ContentType(typ)))
	must(t, err)
	signed, err := signer.Sign(payload)
	must(t, err)
	token, err := signed.CompactSerialize()
	must(t, err)
	return token
}
