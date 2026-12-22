package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return public, private
}

// signManifest signs a fully populated manifest: returns the JSON body
// served as manifest.json and the hex signature served as manifest.sig.
func signManifest(t *testing.T, private ed25519.PrivateKey, manifest *Manifest) (string, string) {
	t.Helper()
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	signature := hex.EncodeToString(ed25519.Sign(private, body))
	return string(body), signature
}

// releaseServer serves manifest.json, manifest.sig and the download.
func releaseServer(t *testing.T, manifestBody, signature string, payload []byte) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(manifestBody))
	})
	mux.HandleFunc("/manifest.sig", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(signature))
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	})
	return httptest.NewServer(mux)
}

// serve publishes one signed release and returns its server, checking
// config and the manifest bytes the tests reuse.
func serve(t *testing.T, private ed25519.PrivateKey, manifest Manifest, payload []byte) (*httptest.Server, Config, Manifest) {
	t.Helper()
	public := ed25519.PrivateKey(private).Public().(ed25519.PublicKey)
	body, signature := signManifest(t, private, &manifest)
	server := releaseServer(t, body, signature, payload)
	return server, Config{BaseURL: server.URL, PublicKey: public, Client: server.Client()}, manifest
}

func sha256Hex(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"v1.2.3", "1.2.3", 0},
		{"1.2.3", "1.2.4", -1},
		{"1.10.0", "1.9.0", 1},
		{"2.0.0", "1.99.99", 1},
		{"1.0", "1.0.0", 0},
	}
	for _, testCase := range cases {
		if got := compareVersions(testCase.a, testCase.b); got != testCase.want {
			t.Fatalf("compareVersions(%q, %q) = %d, want %d", testCase.a, testCase.b, got, testCase.want)
		}
	}
}

func TestCheckAcceptsSignedManifest(t *testing.T) {
	_, private := testKey(t)
	payload := []byte("new binary bytes")
	manifest := Manifest{Version: "1.2.3", URL: "/download", SHA256: sha256Hex(payload)}
	server, cfg, _ := serve(t, private, manifest, payload)
	defer server.Close()

	release, err := Check(context.Background(), "1.2.2", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if release == nil || release.Manifest.Version != "1.2.3" {
		t.Fatalf("release = %+v", release)
	}

	// Current version equal or newer yields no release.
	if release, err := Check(context.Background(), "1.2.3", cfg); err != nil || release != nil {
		t.Fatalf("equal version: release = %+v, err = %v", release, err)
	}
	if release, err := Check(context.Background(), "1.3.0", cfg); err != nil || release != nil {
		t.Fatalf("newer version: release = %+v, err = %v", release, err)
	}
}

func TestCheckRejectsTamperedAndWrongKey(t *testing.T) {
	public, private := testKey(t)
	payload := []byte("payload")
	manifest := Manifest{Version: "1.2.3", URL: "/download", SHA256: sha256Hex(payload)}

	// Tampered manifest: signature belongs to the original body.
	wrong := Manifest{Version: "9.9.9", URL: "/download", SHA256: sha256Hex(payload)}
	_, signature := signManifest(t, private, &manifest)
	tamperedServer := releaseServer(t, mustJSON(t, wrong), signature, payload)
	defer tamperedServer.Close()
	if _, err := Check(context.Background(), "1.0.0", Config{BaseURL: tamperedServer.URL, PublicKey: public, Client: tamperedServer.Client()}); err == nil {
		t.Fatal("tampered manifest must fail verification")
	}

	// Signature from another key.
	otherPrivate := func() ed25519.PrivateKey {
		_, private := testKey(t)
		return private
	}()
	_, otherSignature := signManifest(t, otherPrivate, &manifest)
	otherServer := releaseServer(t, mustJSON(t, manifest), otherSignature, payload)
	defer otherServer.Close()
	if _, err := Check(context.Background(), "1.0.0", Config{BaseURL: otherServer.URL, PublicKey: public, Client: otherServer.Client()}); err == nil {
		t.Fatal("signature from another key must fail")
	}
}

func mustJSON(t *testing.T, manifest Manifest) string {
	t.Helper()
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestCheckUnconfiguredFailsClosed(t *testing.T) {
	DefaultPublicKeyHex = ""
	defer func() { DefaultPublicKeyHex = "" }()
	if _, err := Check(context.Background(), "1.0.0", Config{}); err == nil {
		t.Fatal("missing signing key must disable update checks with an error")
	}
}

func TestCheckRejectsWrongKeyLength(t *testing.T) {
	_, private := testKey(t)
	manifest := Manifest{Version: "1.2.3", URL: "/download", SHA256: sha256Hex([]byte("payload"))}
	server, _, _ := serve(t, private, manifest, []byte("payload"))
	defer server.Close()
	// A short key used to panic inside ed25519.Verify; it must fail closed.
	if _, err := Check(context.Background(), "1.0.0", Config{
		BaseURL:   server.URL,
		PublicKey: ed25519.PublicKey([]byte("too short")),
		Client:    server.Client(),
	}); err == nil {
		t.Fatal("short public key must be rejected, not panic")
	}
	if _, err := Check(context.Background(), "1.0.0", Config{
		BaseURL:   server.URL,
		PublicKey: ed25519.PublicKey(make([]byte, 33)),
		Client:    server.Client(),
	}); err == nil {
		t.Fatal("33-byte public key must be rejected")
	}
}

// applyVerified runs the full Check -> Apply flow against a live channel.
func applyVerified(t *testing.T, server *httptest.Server, cfg Config, target string) error {
	t.Helper()
	release, err := Check(context.Background(), "1.0.0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if release == nil {
		t.Fatal("expected an update candidate")
	}
	return Apply(context.Background(), release, target, cfg, nil)
}

func TestApplyVerifiesAndSwaps(t *testing.T) {
	_, private := testKey(t)
	payload := []byte("binary payload v2")
	manifest := Manifest{Version: "1.2.3", URL: "/download", SHA256: sha256Hex(payload)}
	server, cfg, _ := serve(t, private, manifest, payload)
	defer server.Close()

	directory := t.TempDir()
	target := filepath.Join(directory, "gide.exe")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applyVerified(t, server, cfg, target); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != "binary payload v2" {
		t.Fatalf("target after update = %q, %v", content, err)
	}
	matches, _ := filepath.Glob(filepath.Join(directory, "gide-update-*"))
	if len(matches) != 0 {
		t.Fatalf("temp download files left behind: %v", matches)
	}
}

func TestApplyRejectsUnsignedRelease(t *testing.T) {
	_, private := testKey(t)
	payload := []byte("payload")
	manifest := Manifest{Version: "1.2.3", URL: "/download", SHA256: sha256Hex(payload)}
	server, cfg, _ := serve(t, private, manifest, payload)
	defer server.Close()
	// A hand-built Release without the verified signature bytes must not
	// skip verification in Apply.
	handmade := &Release{Manifest: manifest}
	handmade.Manifest.URL = server.URL + "/download"
	directory := t.TempDir()
	target := filepath.Join(directory, "gide.exe")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := Apply(context.Background(), handmade, target, cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "release verification") {
		t.Fatalf("err = %v", err)
	}
	content, _ := os.ReadFile(target)
	if string(content) != "old binary" {
		t.Fatalf("target was modified despite failed verification: %q", content)
	}
}

func TestApplyCancelledContextLeavesTargetUntouched(t *testing.T) {
	_, private := testKey(t)
	payload := []byte(strings.Repeat("x", 64<<10))
	manifest := Manifest{Version: "1.2.3", URL: "/download", SHA256: sha256Hex(payload)}
	// manifest.json and manifest.sig answer immediately; the download
	// handler hangs until the test cancels.
	mux := http.NewServeMux()
	body, signature := signManifest(t, private, &manifest)
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc("/manifest.sig", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(signature))
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(5 * time.Second)
		_, _ = w.Write(payload)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	cfg := Config{
		BaseURL:   server.URL,
		PublicKey: ed25519.PrivateKey(private).Public().(ed25519.PublicKey),
		Client:    server.Client(),
	}
	release, err := Check(context.Background(), "1.0.0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	target := filepath.Join(directory, "gide.exe")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	applyCtx, applyCancel := context.WithCancel(context.Background())
	applyCancel()
	err = Apply(applyCtx, release, target, Config{Client: server.Client()}, nil)
	if err == nil {
		t.Fatal("cancelled Apply must fail")
	}
	content, _ := os.ReadFile(target)
	if string(content) != "old binary" {
		t.Fatalf("target modified despite cancellation: %q", content)
	}
	matches, _ := filepath.Glob(filepath.Join(directory, "gide-update-*"))
	if len(matches) != 0 {
		t.Fatalf("temp download files left behind: %v", matches)
	}
}

func TestApplyCreatesMissingDirectory(t *testing.T) {
	_, private := testKey(t)
	payload := []byte("payload")
	manifest := Manifest{Version: "1.2.3", URL: "/download", SHA256: sha256Hex(payload)}
	server, cfg, _ := serve(t, private, manifest, payload)
	defer server.Close()
	// Missing directories are created automatically; the swap happens
	// as usual.
	target := filepath.Join(t.TempDir(), "nested", "gide.exe")
	if err := applyVerified(t, server, cfg, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal(err)
	}
}

func TestApplyRejectsHashMismatch(t *testing.T) {
	_, private := testKey(t)
	payload := []byte("payload")
	manifest := Manifest{Version: "1.2.3", URL: "/download", SHA256: sha256Hex(payload)}
	// The channel serves good bytes while the manifest hashes different
	// bytes; Check still verifies the signature, Apply must catch it.
	server, cfg, _ := serve(t, private, manifest, []byte("wrong bytes"))
	defer server.Close()
	directory := t.TempDir()
	target := filepath.Join(directory, "gide.exe")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := applyVerified(t, server, cfg, target)
	if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("err = %v", err)
	}
	content, _ := os.ReadFile(target)
	if string(content) != "old binary" {
		t.Fatalf("target was modified despite mismatch: %q", content)
	}
}

func TestApplyRetainsExecutableMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file mode bits are not meaningful on Windows")
	}
	_, private := testKey(t)
	payload := []byte("payload")
	manifest := Manifest{Version: "1.2.3", URL: "/download", SHA256: sha256Hex(payload)}
	server, cfg, _ := serve(t, private, manifest, payload)
	defer server.Close()
	directory := t.TempDir()
	target := filepath.Join(directory, "gide")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applyVerified(t, server, cfg, target); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("updated binary lost its executable bit: %v", info.Mode())
	}
}
