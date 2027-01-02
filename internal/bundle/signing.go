package bundle

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Keygen creates a new ed25519 keypair for bundle signing. The private key
// (hex-encoded seed) is written to privPath with file mode 0600, and the
// matching public key to privPath+".pub" with mode 0644 - the operator copies
// that .pub file to the field laptop alongside the bundle. Keygen also
// returns the public key hex for display.
func Keygen(privPath string) (string, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", fmt.Errorf("generate key: %w", err)
	}
	if err := os.WriteFile(privPath, []byte(hex.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("write private key: %w", err)
	}
	pubHex := hex.EncodeToString(pub)
	if err := os.WriteFile(privPath+".pub", []byte(pubHex+"\n"), 0o644); err != nil {
		return "", fmt.Errorf("write public key: %w", err)
	}
	return pubHex, nil
}

// loadPrivate reads a hex-encoded ed25519 seed and reconstructs the key.
func loadPrivate(privPath string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(privPath)
	if err != nil {
		return nil, fmt.Errorf("read private key: %w", err)
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("decode private key: %w", err)
	}
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("private key seed is %d bytes, want %d", len(seed), ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// loadPublic reads a hex-encoded ed25519 public key.
func loadPublic(pubPath string) (ed25519.PublicKey, error) {
	raw, err := os.ReadFile(pubPath)
	if err != nil {
		return nil, fmt.Errorf("read public key: %w", err)
	}
	pub, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("decode public key: %w", err)
	}
	if len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key is %d bytes, want %d", len(pub), ed25519.PublicKeySize)
	}
	return pub, nil
}

// SignManifest signs the exact bytes of the manifest file with the private
// key and writes a detached base64 signature next to it as
// <manifest>.sig. The manifest is signed after every hash in it is computed,
// so a signature covers the complete file inventory.
func SignManifest(privPath, manifestPath string) error {
	priv, err := loadPrivate(privPath)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	sig := ed25519.Sign(priv, data)
	sigPath := manifestPath + ".sig"
	if err := os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644); err != nil {
		return fmt.Errorf("write signature: %w", err)
	}
	return nil
}

// VerifyManifest checks the detached signature over the manifest file against
// the operator's public key. A signature that does not match means the
// manifest was regenerated or edited after signing - which is exactly the
// tamper path an unsigned manifest allowed.
func VerifyManifest(pubPath, manifestPath, sigPath string) error {
	pub, err := loadPublic(pubPath)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	raw, err := os.ReadFile(sigPath)
	if err != nil {
		return fmt.Errorf("read signature: %w", err)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return fmt.Errorf("decode signature: %w", err)
	}
	if !ed25519.Verify(pub, data, sig) {
		return errors.New("signature does not match the manifest: the bundle was modified after signing")
	}
	return nil
}
