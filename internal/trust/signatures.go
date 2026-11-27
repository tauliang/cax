package trust

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/go-jose/go-jose/v4"
)

const maxTokenSize = 64 * 1024

// Sign produces a compact ES256 JWS with an authenticated document type. The
// caller chooses a distinct type for each protocol, such as cax-consent+jwt.
func Sign(value any, key *ecdsa.PrivateKey, typ string) (string, error) {
	if err := validateSigningPrivate(key); err != nil {
		return "", err
	}
	if !validType(typ) {
		return "", errors.New("trust: invalid document type")
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return "", errors.New("trust: invalid signed payload")
	}
	if len(payload) > maxTokenSize {
		return "", errors.New("trust: signed payload too large")
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, (&jose.SignerOptions{}).WithType(jose.ContentType(typ)))
	if err != nil {
		return "", err
	}
	signed, err := signer.Sign(payload)
	if err != nil {
		return "", err
	}
	token, err := signed.CompactSerialize()
	if err != nil {
		return "", err
	}
	if len(token) > maxTokenSize {
		return "", errors.New("trust: signed token too large")
	}
	return token, nil
}

// Verify authenticates the protected type and ES256 signature using only the
// explicitly supplied public key. Token-provided key material/URLs are rejected.
// Protocol-specific claims and expiry belong to the caller's typed validator.
func Verify(token string, key *ecdsa.PublicKey, typ string, dst any) error {
	if err := validateSigningPublic(key); err != nil {
		return err
	}
	if !validType(typ) || dst == nil {
		return errors.New("trust: invalid verification parameters")
	}
	if err := compactHeader(token, 3, map[string]string{"alg": "ES256", "typ": typ}); err != nil {
		return err
	}
	signed, err := jose.ParseSignedCompact(token, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		return errors.New("trust: malformed signed token")
	}
	payload, err := signed.Verify(key)
	if err != nil {
		return errors.New("trust: invalid signature")
	}
	if err := json.Unmarshal(payload, dst); err != nil {
		return errors.New("trust: invalid signed payload schema")
	}
	return nil
}

func validType(typ string) bool {
	if len(typ) == 0 || len(typ) > 128 {
		return false
	}
	for _, ch := range typ {
		if ch < 33 || ch > 126 {
			return false
		}
	}
	return true
}

// compactHeader restricts the entire protected header to the known contract.
// Compact serialization prevents unprotected header substitution; rejecting
// duplicate keys avoids disagreement between different JSON consumers.
func compactHeader(token string, parts int, expected map[string]string) error {
	if len(token) == 0 || len(token) > maxTokenSize || strings.Count(token, ".") != parts-1 {
		return errors.New("trust: invalid compact token size or shape")
	}
	encoded, _, _ := strings.Cut(token, ".")
	header, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return errors.New("trust: invalid protected header")
	}
	dec := json.NewDecoder(bytes.NewReader(header))
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return errors.New("trust: invalid protected header")
	}
	seen := make(map[string]bool, len(expected))
	for dec.More() {
		field, err := dec.Token()
		if err != nil {
			return errors.New("trust: invalid protected header")
		}
		name, ok := field.(string)
		want, allowed := expected[name]
		if !ok || !allowed || seen[name] {
			return errors.New("trust: forbidden protected header")
		}
		var value string
		if err := dec.Decode(&value); err != nil || value != want {
			return errors.New("trust: unexpected protected header value")
		}
		seen[name] = true
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		return errors.New("trust: invalid protected header")
	}
	if len(seen) != len(expected) {
		return errors.New("trust: missing protected header")
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trust: trailing protected header data")
	}
	return nil
}

// Thumbprint returns the RFC 8705 SHA-256 certificate confirmation value.
func Thumbprint(cert *x509.Certificate) string {
	if cert == nil || len(cert.Raw) == 0 {
		return ""
	}
	sum := sha256.Sum256(cert.Raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
