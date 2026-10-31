package trust

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
)

func TestProvisionedKeysRoundTripWithPrivatePermissions(t *testing.T) {
	keys, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "keys")
	if err := WriteKeys(dir, keys); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !keys.Signing.Equal(loaded.Signing) || !keys.Encryption.Equal(loaded.Encryption) || !bytes.Equal(keys.Derivation, loaded.Derivation) {
		t.Fatal("private keys changed across restart")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected three key files, got %d", len(entries))
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("%s has mode %o", entry.Name(), info.Mode().Perm())
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		block, rest := pem.Decode(data)
		if block == nil || len(rest) != 0 {
			t.Fatal("keys must use a single PEM block")
		}
		if entry.Name() != "derivation.pem" {
			if block.Type != "PRIVATE KEY" {
				t.Fatal("private key is not PKCS8 PEM")
			}
			if _, err := x509.ParsePKCS8PrivateKey(block.Bytes); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := WriteKeys(dir, keys); err == nil {
		t.Fatal("overwrote existing key material")
	}
	loadedAgain, err := LoadKeys(dir)
	if err != nil || !loadedAgain.Signing.Equal(keys.Signing) {
		t.Fatalf("failed write damaged keys: %v", err)
	}
}

func TestLoadKeysRejectsUnsafeOrMalformedPrivateFiles(t *testing.T) {
	keys := testKeys(t)
	tests := []struct {
		name   string
		mutate func(*testing.T, string)
	}{
		{"world readable", func(t *testing.T, dir string) { must(t, os.Chmod(filepath.Join(dir, "signing.pem"), 0644)) }},
		{"symlink", func(t *testing.T, dir string) {
			path := filepath.Join(dir, "signing.pem")
			must(t, os.Rename(path, filepath.Join(dir, "original.pem")))
			must(t, os.Symlink("original.pem", path))
		}},
		{"malformed PEM", func(t *testing.T, dir string) {
			must(t, os.WriteFile(filepath.Join(dir, "signing.pem"), []byte("bad"), 0600))
		}},
		{"trailing data", func(t *testing.T, dir string) {
			path := filepath.Join(dir, "signing.pem")
			data, err := os.ReadFile(path)
			must(t, err)
			must(t, os.WriteFile(path, append(data, []byte("extra")...), 0600))
		}},
		{"wrong key type", func(t *testing.T, dir string) {
			data, err := os.ReadFile(filepath.Join(dir, "encryption.pem"))
			must(t, err)
			must(t, os.WriteFile(filepath.Join(dir, "signing.pem"), data, 0600))
		}},
		{"short derivation root", func(t *testing.T, dir string) {
			data := pem.EncodeToMemory(&pem.Block{Type: "CAX DERIVATION KEY", Bytes: []byte("short")})
			must(t, os.WriteFile(filepath.Join(dir, "derivation.pem"), data, 0600))
		}},
		{"oversized file", func(t *testing.T, dir string) {
			must(t, os.WriteFile(filepath.Join(dir, "encryption.pem"), bytes.Repeat([]byte{'a'}, 17000), 0600))
		}},
		{"missing file", func(t *testing.T, dir string) { must(t, os.Remove(filepath.Join(dir, "derivation.pem"))) }},
		{"directory in place of file", func(t *testing.T, dir string) {
			path := filepath.Join(dir, "signing.pem")
			must(t, os.Remove(path))
			must(t, os.Mkdir(path, 0700))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			must(t, WriteKeys(dir, keys))
			tt.mutate(t, dir)
			if _, err := LoadKeys(dir); err == nil {
				t.Fatal("accepted unsafe key file")
			}
		})
	}
}

func TestWriteKeysPreservesUnrelatedFilesAndRejectsInvalidKeys(t *testing.T) {
	keys := testKeys(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "encryption.pem")
	must(t, os.WriteFile(path, []byte("unrelated"), 0600))
	if err := WriteKeys(dir, keys); err == nil {
		t.Fatal("overwrote unrelated file")
	}
	data, err := os.ReadFile(path)
	must(t, err)
	if string(data) != "unrelated" {
		t.Fatal("damaged unrelated file")
	}
	if _, err := os.Stat(filepath.Join(dir, "signing.pem")); !os.IsNotExist(err) {
		t.Fatal("left partially provisioned keys")
	}
	otherCurve, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	must(t, err)
	weakRSA, err := rsa.GenerateKey(rand.Reader, 1024)
	must(t, err)
	for _, invalid := range []Keys{{}, {Signing: otherCurve, Encryption: keys.Encryption, Derivation: keys.Derivation}, {Signing: keys.Signing, Encryption: weakRSA, Derivation: keys.Derivation}, {Signing: keys.Signing, Encryption: keys.Encryption, Derivation: []byte("short")}} {
		if err := WriteKeys(filepath.Join(t.TempDir(), "keys"), invalid); err == nil {
			t.Fatal("accepted invalid keys")
		}
	}
	file := filepath.Join(t.TempDir(), "file")
	must(t, os.WriteFile(file, nil, 0600))
	if err := WriteKeys(file, keys); err == nil {
		t.Fatal("accepted file as directory")
	}
	link := filepath.Join(t.TempDir(), "link")
	must(t, os.Symlink(t.TempDir(), link))
	if err := WriteKeys(link, keys); err == nil {
		t.Fatal("accepted symlink directory")
	}
	if _, err := LoadKeys(link); err == nil {
		t.Fatal("loaded symlink directory")
	}
}

func TestProvisionRejectsSharedDirectory(t *testing.T) {
	keys := testKeys(t)
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0777))
	if err := WriteKeys(dir, keys); err == nil {
		t.Fatal("provisioned keys in a directory where other users can replace private files")
	}
}

func TestKeyUseRejectsInconsistentPrivateMaterial(t *testing.T) {
	keys := testKeys(t)
	noScalar := *keys.Signing
	noScalar.D = nil
	zeroScalar := *keys.Signing
	zeroScalar.D = big.NewInt(0)
	wrongScalar := *keys.Signing
	wrongScalar.D = big.NewInt(1)
	for _, key := range []*ecdsa.PrivateKey{&noScalar, &zeroScalar, &wrongScalar} {
		if _, err := Sign(map[string]bool{"ok": true}, key, "doc+jwt"); err == nil {
			t.Fatal("signed with inconsistent private key")
		}
	}
	brokenRSA := &rsa.PrivateKey{PublicKey: keys.Encryption.PublicKey}
	if _, err := Open("invalid", brokenRSA, &keys.Signing.PublicKey, Expect{}); err == nil {
		t.Fatal("used RSA key with missing private factors")
	}
}

func testKeys(t *testing.T) Keys { t.Helper(); keys, err := NewKeys(); must(t, err); return keys }
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
