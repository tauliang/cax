// Package trust implements the internal CAX assertion cryptographic boundary.
package trust

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
)

// DeriveSubject returns an agency-specific opaque subject. Keep the derivation
// root when rotating signing/certificate keys. Replacing this root changes
// subjects and requires an explicitly authorized agency account migration.
func DeriveSubject(key []byte, issuer, upstreamSubject, cspID, agencyID string) (string, error) {
	return derive(key, "subject", agencyID, issuer, upstreamSubject, cspID, agencyID)
}

// DeriveSession creates a correlation handle scoped to one agency and context.
func DeriveSession(key []byte, contextHandle, agencyID string) (string, error) {
	return derive(key, "session", agencyID, contextHandle, agencyID)
}

func derive(root []byte, domain, agency string, fields ...string) (string, error) {
	if len(root) < 32 || agency == "" {
		return "", errors.New("trust: derivation requires a 256-bit root and agency")
	}
	for _, field := range fields {
		if field == "" {
			return "", errors.New("trust: missing derivation context")
		}
	}
	// Each agency and protocol receives its own HMAC key. Length prefixes make
	// input unambiguous even when identifiers contain separators or NUL bytes.
	agencyMAC := hmac.New(sha256.New, root)
	agencyMAC.Write(frame("cax:derivation-key:v1", domain, agency))
	mac := hmac.New(sha256.New, agencyMAC.Sum(nil))
	mac.Write(frame(append([]string{"cax:" + domain + ":v1"}, fields...)...))
	return "v1." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func frame(fields ...string) []byte {
	var input []byte
	for _, field := range fields {
		input = binary.BigEndian.AppendUint64(input, uint64(len(field)))
		input = append(input, field...)
	}
	return input
}
