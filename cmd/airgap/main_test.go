package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rahmankhanjohn/airgap-ai-stack/internal/bundle"
)

func TestWaitForHealthHitsAHealthyEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	if !waitForHealth(srv.URL, 3, 10*time.Millisecond) {
		t.Error("waitForHealth returned false for a healthy endpoint")
	}
}

func TestWaitForHealthGivesUpOnADeadEndpoint(t *testing.T) {
	// Nothing listens on this port.
	if waitForHealth("http://127.0.0.1:1/health", 2, 10*time.Millisecond) {
		t.Error("waitForHealth returned true for a closed port")
	}
}

func TestResolveModelPrefersOverrideThenManifestRole(t *testing.T) {
	m := &bundle.Manifest{
		Files: []bundle.FileEntry{
			{Path: "models/a.gguf", Role: "model"},
			{Path: "eval.json", Role: "eval"},
		},
	}
	got, err := resolveModel("/bundle", m, "override.gguf")
	if err != nil || got != "override.gguf" {
		t.Errorf("override: got %q, err %v", got, err)
	}
	got, err = resolveModel("/bundle", m, "")
	if err != nil || got != "/bundle/models/a.gguf" {
		t.Errorf("manifest role: got %q, err %v", got, err)
	}
	empty := &bundle.Manifest{}
	if _, err := resolveModel("/bundle", empty, ""); err == nil {
		t.Error("resolveModel accepted a manifest with no model file")
	}
}

func TestResolveRuntimeFallsBackToBundleBin(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin", "llama-server")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write: %v", err)
	}
	m := &bundle.Manifest{Runtime: bundle.RuntimeSpec{Binary: "llama-server"}}
	got, err := resolveRuntime(dir, m, "")
	if err != nil {
		t.Fatalf("resolveRuntime: %v", err)
	}
	if filepath.ToSlash(got) != filepath.ToSlash(bin) {
		t.Errorf("resolved %q, want the bundle bin/ copy %q", got, bin)
	}
	if _, err := resolveRuntime(dir, &bundle.Manifest{Runtime: bundle.RuntimeSpec{Binary: "definitely-missing-runtime"}}, ""); err == nil {
		t.Error("resolveRuntime accepted a missing runtime with no bundle fallback")
	}
}
