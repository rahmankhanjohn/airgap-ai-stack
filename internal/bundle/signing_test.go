package bundle

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestKeygenWritesKeypairFiles(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "airgap.signing.key")
	pub, err := Keygen(priv)
	if err != nil {
		t.Fatalf("Keygen: %v", err)
	}
	if len(pub) != 64 { // 32 bytes hex
		t.Errorf("pubkey length = %d, want 64 hex chars", len(pub))
	}
	seed := readTrimmed(t, priv)
	if len(seed) != 64 { // 32-byte seed hex
		t.Errorf("seed length = %d, want 64 hex chars", len(seed))
	}
	if info, err := os.Stat(priv); err != nil {
		t.Fatalf("stat private key: %v", err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		// POSIX modes are a no-op on Windows; the 0600 intent targets the
		// Linux field laptop the kit actually runs on.
		t.Errorf("private key mode = %v, want 0600", info.Mode().Perm())
	}
	if got := readTrimmed(t, priv+".pub"); got != pub {
		t.Errorf(".pub file = %q, want %q", got, pub)
	}
	// Two keygens must produce different keys.
	pub2, err := Keygen(priv + ".2")
	if err != nil {
		t.Fatalf("Keygen 2: %v", err)
	}
	if pub2 == pub {
		t.Error("two keygen calls produced the same public key")
	}
}

func TestSignVerifyRoundtrip(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "airgap.signing.key")
	if _, err := Keygen(priv); err != nil {
		t.Fatalf("Keygen: %v", err)
	}
	manifest := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifest, []byte(`{"name":"demo","files":[]}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if err := SignManifest(priv, manifest); err != nil {
		t.Fatalf("SignManifest: %v", err)
	}
	if _, err := os.Stat(manifest + ".sig"); err != nil {
		t.Fatalf("signature file missing: %v", err)
	}
	if err := VerifyManifest(priv+".pub", manifest, manifest+".sig"); err != nil {
		t.Fatalf("VerifyManifest on an untouched bundle: %v", err)
	}
}

func TestVerifyDetectsTampering(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "airgap.signing.key")
	if _, err := Keygen(priv); err != nil {
		t.Fatalf("Keygen: %v", err)
	}
	manifest := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifest, []byte(`{"name":"demo","files":[]}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if err := SignManifest(priv, manifest); err != nil {
		t.Fatalf("SignManifest: %v", err)
	}
	// The tamper path the unsigned manifest allowed: edit after signing.
	if err := os.WriteFile(manifest, []byte(`{"name":"demo","files":[{"path":"extra.gguf"}]}`), 0o644); err != nil {
		t.Fatalf("tamper manifest: %v", err)
	}
	err := VerifyManifest(priv+".pub", manifest, manifest+".sig")
	if err == nil {
		t.Fatal("VerifyManifest accepted a tampered manifest")
	}
	if !strings.Contains(err.Error(), "signature does not match") {
		t.Errorf("error = %v, want a signature mismatch", err)
	}
}

func TestVerifyRejectsWrongKey(t *testing.T) {
	dir := t.TempDir()
	privA := filepath.Join(dir, "a.key")
	privB := filepath.Join(dir, "b.key")
	if _, err := Keygen(privA); err != nil {
		t.Fatalf("Keygen A: %v", err)
	}
	if _, err := Keygen(privB); err != nil {
		t.Fatalf("Keygen B: %v", err)
	}
	manifest := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifest, []byte(`{}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if err := SignManifest(privA, manifest); err != nil {
		t.Fatalf("SignManifest: %v", err)
	}
	if err := VerifyManifest(privB+".pub", manifest, manifest+".sig"); err == nil {
		t.Error("VerifyManifest accepted a signature from a different key")
	}
}

func readTrimmed(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return strings.TrimSpace(string(raw))
}
