package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"gide/internal/update"
)

// TestReleaseToolRoundTrip publishes a signed release through the real
// release tool helpers and verifies gide update --check accepts it.
func TestReleaseToolRoundTrip(t *testing.T) {
	directory := t.TempDir()
	binary := filepath.Join(directory, "gide.exe")
	if err := os.WriteFile(binary, []byte("release payload"), 0o755); err != nil {
		t.Fatal(err)
	}

	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	manifest, err := buildManifest(binary, "1.2.3", "/download")
	if err != nil {
		t.Fatal(err)
	}
	if manifest.SHA256 != update.SHA256Hex([]byte("release payload")) {
		t.Fatalf("manifest hash = %q", manifest.SHA256)
	}
	manifestBody, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(directory, "manifest.json")
	if err := os.WriteFile(manifestPath, manifestBody, 0o644); err != nil {
		t.Fatal(err)
	}

	signature, err := update.SignManifest(private, &manifest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hex.DecodeString(signature); err != nil {
		t.Fatalf("signature is not hex: %v", err)
	}

	// Serve manifest.json + manifest.sig + the binary itself.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = w.Write(manifestBody)
		case "/manifest.sig":
			_, _ = w.Write([]byte(signature + "\n"))
		case "/download":
			_, _ = w.Write([]byte("release payload"))
		}
	}))
	defer server.Close()

	release, err := update.Check(context.Background(), "1.2.2", update.Config{
		BaseURL:   server.URL,
		PublicKey: public,
		Client:    server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if release == nil || release.Manifest.Version != "1.2.3" {
		t.Fatalf("release = %+v", release)
	}

	// A genuinely different key must reject the same channel.
	otherPublic, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := update.Check(context.Background(), "1.2.2", update.Config{
		BaseURL:   server.URL,
		PublicKey: otherPublic,
		Client:    server.Client(),
	}); err == nil {
		t.Fatal("wrong key must reject the manifest")
	}
}

func TestBuildManifestRejectsMissingBinary(t *testing.T) {
	if _, err := buildManifest(filepath.Join(t.TempDir(), "missing"), "1.0.0", "https://x/gide"); err == nil {
		t.Fatal("missing binary must fail")
	}
}
