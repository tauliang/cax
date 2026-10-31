package trust

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// Keys contains local development/provisioning material. Service deployments
// must distribute only the private keys required by each process.
type Keys struct {
	Signing    *ecdsa.PrivateKey
	Encryption *rsa.PrivateKey
	Derivation []byte
}

// NewKeys generates independent signing, encryption, and derivation keys.
func NewKeys() (Keys, error) {
	signing, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Keys{}, err
	}
	encryption, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return Keys{}, err
	}
	root := make([]byte, 32)
	if _, err := rand.Read(root); err != nil {
		return Keys{}, err
	}
	return Keys{Signing: signing, Encryption: encryption, Derivation: root}, nil
}

func validateSigningPublic(key *ecdsa.PublicKey) error {
	if key == nil || key.Curve != elliptic.P256() || key.X == nil || key.Y == nil || !key.Curve.IsOnCurve(key.X, key.Y) {
		return errors.New("trust: ES256 requires a valid P-256 public key")
	}
	return nil
}

func validateSigningPrivate(key *ecdsa.PrivateKey) error {
	if key == nil {
		return errors.New("trust: missing signing key")
	}
	if err := validateSigningPublic(&key.PublicKey); err != nil {
		return err
	}
	if key.D == nil || key.D.Sign() <= 0 || key.D.Cmp(key.Curve.Params().N) >= 0 {
		return errors.New("trust: invalid signing private key")
	}
	x, y := key.Curve.ScalarBaseMult(key.D.Bytes())
	if x.Cmp(key.X) != 0 || y.Cmp(key.Y) != 0 {
		return errors.New("trust: inconsistent signing key")
	}
	return nil
}

func validateEncryptionPublic(key *rsa.PublicKey) error {
	if key == nil || key.N == nil || key.N.BitLen() < 2048 || key.N.BitLen() > 8192 || key.E < 65537 || key.E%2 == 0 {
		return errors.New("trust: encryption requires a 2048-8192 bit RSA key")
	}
	return nil
}

func validateEncryptionPrivate(key *rsa.PrivateKey) error {
	if key == nil {
		return errors.New("trust: missing decryption key")
	}
	if err := validateEncryptionPublic(&key.PublicKey); err != nil {
		return err
	}
	if err := key.Validate(); err != nil {
		return errors.New("trust: invalid decryption key")
	}
	return nil
}

func validateKeys(keys Keys) error {
	if err := validateSigningPrivate(keys.Signing); err != nil {
		return err
	}
	if err := validateEncryptionPrivate(keys.Encryption); err != nil {
		return err
	}
	if len(keys.Derivation) != 32 {
		return errors.New("trust: derivation root must be 256 bits")
	}
	return nil
}

// WriteKeys provisions new private PEM files with mode 0600. It never replaces
// an existing file. A failed provision removes only files created by this call.
func WriteKeys(dir string, keys Keys) (err error) {
	if err := validateKeys(keys); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := validateKeyDirectory(dir); err != nil {
		return err
	}
	signing, err := x509.MarshalPKCS8PrivateKey(keys.Signing)
	if err != nil {
		return err
	}
	encryption, err := x509.MarshalPKCS8PrivateKey(keys.Encryption)
	if err != nil {
		return err
	}
	files := []struct {
		name, kind string
		data       []byte
	}{
		{"signing.pem", "PRIVATE KEY", signing},
		{"encryption.pem", "PRIVATE KEY", encryption},
		{"derivation.pem", "CAX DERIVATION KEY", keys.Derivation},
	}
	var created []string
	defer func() {
		if err != nil {
			for _, path := range created {
				_ = os.Remove(path)
			}
		}
	}()
	for _, file := range files {
		path := filepath.Join(dir, file.name)
		out, openErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if openErr != nil {
			return fmt.Errorf("trust: provision %s: %w", file.name, openErr)
		}
		created = append(created, path)
		writeErr := pem.Encode(out, &pem.Block{Type: file.kind, Bytes: file.data})
		closeErr := out.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func validateKeyDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("trust: key directory must be a real directory")
	}
	if info.Mode().Perm()&0022 != 0 {
		return errors.New("trust: key directory must not be writable by other users")
	}
	return nil
}

// LoadKeys rejects symlinks, nonregular files, group/world access, oversized or
// malformed PEM, unexpected key types, and cryptographically unsafe keys.
func LoadKeys(dir string) (Keys, error) {
	if err := validateKeyDirectory(dir); err != nil {
		return Keys{}, err
	}
	signingDER, err := readPrivatePEM(filepath.Join(dir, "signing.pem"), "PRIVATE KEY")
	if err != nil {
		return Keys{}, err
	}
	encryptionDER, err := readPrivatePEM(filepath.Join(dir, "encryption.pem"), "PRIVATE KEY")
	if err != nil {
		return Keys{}, err
	}
	root, err := readPrivatePEM(filepath.Join(dir, "derivation.pem"), "CAX DERIVATION KEY")
	if err != nil {
		return Keys{}, err
	}
	signing, err := x509.ParsePKCS8PrivateKey(signingDER)
	if err != nil {
		return Keys{}, errors.New("trust: invalid signing PKCS8")
	}
	encryption, err := x509.ParsePKCS8PrivateKey(encryptionDER)
	if err != nil {
		return Keys{}, errors.New("trust: invalid encryption PKCS8")
	}
	signKey, signingOK := signing.(*ecdsa.PrivateKey)
	encKey, encryptionOK := encryption.(*rsa.PrivateKey)
	if !signingOK || !encryptionOK {
		return Keys{}, errors.New("trust: unexpected private key type")
	}
	keys := Keys{Signing: signKey, Encryption: encKey, Derivation: root}
	if err := validateKeys(keys); err != nil {
		return Keys{}, err
	}
	return keys, nil
}

func readPrivatePEM(path, kind string) ([]byte, error) {
	// O_NOFOLLOW closes the lstat/open symlink race for the final component.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("trust: unsafe private key file mode")
	}
	data, err := io.ReadAll(io.LimitReader(file, 16385))
	if err != nil {
		return nil, err
	}
	if len(data) > 16384 {
		return nil, errors.New("trust: private key file too large")
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != kind || len(block.Headers) != 0 || len(rest) != 0 {
		return nil, errors.New("trust: invalid private key PEM")
	}
	return block.Bytes, nil
}
