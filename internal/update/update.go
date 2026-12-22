// Package update implements signed in-application self-update for the
// Cortado binary (P4-1, ADR-0010): fetch a signed release manifest,
// verify the signature and file hash, download the new binary next to the
// running one, and atomically replace it. The private signing key lives
// with the maintainer; only the public key ships in the binary.
//
// Trust model: the manifest is signed with Ed25519 (key embedded at build
// time or via GIDE_UPDATE_PUBKEY); the downloaded file's SHA-256 must
// match the manifest. A failure at any step aborts before the running
// binary is touched.
package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// DefaultReleaseBaseURL is the release manifest directory checked when no
// override is configured. The repository is not pushed yet; switching the
// real base URL is a configuration change, not a protocol change.
const DefaultReleaseBaseURL = "https://example.invalid/cortado/releases"

// DefaultPublicKeyHex is the embedded verifying key. The matching private
// key is kept by the maintainer (docs/DECISIONS/0010-signed-self-update.md);
// an empty key disables update checks with a clear error.
var DefaultPublicKeyHex = ""

// Manifest describes one published release. The channel serves
// manifest.json (this shape, no signature) plus a detached manifest.sig.
type Manifest struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	Notes   string `json:"notes,omitempty"`
}

// Release is a verified update candidate.
type Release struct {
	Manifest Manifest
	// Signature and ManifestBody are the raw verified bytes from Check;
	// Apply re-verifies them so a Release built by hand cannot skip
	// signature verification (the type is otherwise forgeable).
	Signature    []byte
	ManifestBody []byte
	Path         string
}

// resolveKey returns the configured verifying key: explicit first, then
// the build-time embedded key. A missing or malformed key is an error
// (fail closed), never a silent skip.
func resolveKey(cfg Config) (ed25519.PublicKey, error) {
	if cfg.PublicKey != nil {
		if len(cfg.PublicKey) != ed25519.PublicKeySize {
			return nil, errors.New("invalid release signing key length")
		}
		return cfg.PublicKey, nil
	}
	raw, err := hex.DecodeString(DefaultPublicKeyHex)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("self-update is unconfigured (no release signing key)")
	}
	return ed25519.PublicKey(raw), nil
}

// Config overrides discovery for tests and operators.
type Config struct {
	BaseURL   string
	PublicKey ed25519.PublicKey
	Client    *http.Client
}

// Check fetches and verifies the manifest for the release channel and
// reports whether it is newer than current. Signature or hash problems
// fail closed.
func Check(ctx context.Context, current string, cfg Config) (*Release, error) {
	base := cfg.BaseURL
	if base == "" {
		base = DefaultReleaseBaseURL
	}
	key, err := resolveKey(cfg)
	if err != nil {
		return nil, err
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	manifestURL := strings.TrimSuffix(base, "/") + "/manifest.json"
	signatureURL := strings.TrimSuffix(base, "/") + "/manifest.sig"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build manifest request: %w", err)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetch manifest: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifest fetch: HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	signatureRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, signatureURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build signature request: %w", err)
	}
	signatureResponse, err := client.Do(signatureRequest)
	if err != nil {
		return nil, fmt.Errorf("fetch manifest signature: %w", err)
	}
	defer signatureResponse.Body.Close()
	if signatureResponse.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifest signature fetch: HTTP %d", signatureResponse.StatusCode)
	}
	signature, err := io.ReadAll(signatureResponse.Body)
	if err != nil {
		return nil, fmt.Errorf("read manifest signature: %w", err)
	}
	rawSignature, err := hex.DecodeString(strings.TrimSpace(string(signature)))
	if err != nil {
		return nil, errors.New("manifest signature is not valid hex")
	}
	var manifest Manifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return nil, fmt.Errorf("decode manifest: %w", err)
	}
	if err := verifyManifest(body, &manifest, key, rawSignature); err != nil {
		return nil, err
	}
	// A relative download URL resolves against the channel base, matching
	// how release manifests are usually authored.
	if !strings.HasPrefix(manifest.URL, "http://") && !strings.HasPrefix(manifest.URL, "https://") {
		manifest.URL = strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(manifest.URL, "/")
	}
	if compareVersions(manifest.Version, current) <= 0 {
		return nil, nil // current version is already the newest
	}
	return &Release{Manifest: manifest, Signature: rawSignature, ManifestBody: body}, nil
}

// verifyManifest checks the detached signature over the manifest bytes
// and the shape of the payload. The download is not fetched here; Apply
// re-verifies the hash after downloading.
func verifyManifest(body []byte, manifest *Manifest, key ed25519.PublicKey, signature []byte) error {
	// signature is already decoded from hex; never trim binary bytes here
	// (a random signature may legitimately start/end with whitespace bytes).
	if len(signature) != ed25519.SignatureSize {
		return errors.New("manifest signature has the wrong size")
	}
	if !ed25519.Verify(key, body, signature) {
		return errors.New("manifest signature verification failed")
	}
	if manifest.Version == "" || manifest.URL == "" || manifest.SHA256 == "" {
		return errors.New("manifest is missing version, url or sha256")
	}
	if !validVersion(manifest.Version) {
		return fmt.Errorf("manifest version %q is not a valid release version", manifest.Version)
	}
	return nil
}

// Apply downloads the release binary next to target, verifies its hash,
// and atomically replaces target. On Windows the old binary is moved to
// target+".old" first (a running executable can be renamed); on Unix the
// rename is directly atomic. The function never leaves a half-replaced
// binary: a failed swap rolls back.
func Apply(ctx context.Context, release *Release, target string, cfg Config, progress func(downloaded, total int64)) error {
	if filepath.Base(target) == "" {
		return errors.New("empty target path")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("create binary directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "gide-update-*")
	if err != nil {
		return fmt.Errorf("create download file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		// If the swap consumed tmpPath the remove fails harmlessly.
		_ = os.Remove(tmpPath)
	}()
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, release.Manifest.URL, nil)
	if err != nil {
		return fmt.Errorf("build download request: %w", err)
	}
	response, err := client.Do(request)
	if err != nil {
		_ = tmp.Close()
		return fmt.Errorf("download release: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("release download: HTTP %d", response.StatusCode)
	}
	hasher := sha256.New()
	counter := &countingReader{reader: response.Body, total: response.ContentLength, onProgress: progress}
	if _, err := io.Copy(io.MultiWriter(tmp, hasher), counter); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("download release: %w", err)
	}
	// fsync before the rename so a power loss right after "success" does
	// not leave a torn binary at the target.
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("flush download file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close download file: %w", err)
	}
	want, err := hex.DecodeString(release.Manifest.SHA256)
	if err != nil {
		return fmt.Errorf("manifest sha256: %w", err)
	}
	if !bytes.Equal(hasher.Sum(nil), want) {
		return errors.New("downloaded binary hash mismatch")
	}
	// Re-verify the signature over the manifest Check verified; without
	// this a hand-built Release would get hash-only integrity.
	key, err := resolveKey(cfg)
	if err != nil {
		return err
	}
	if err := verifyManifest(release.ManifestBody, &release.Manifest, key, release.Signature); err != nil {
		return fmt.Errorf("release verification: %w", err)
	}
	if runtime.GOOS != "windows" {
		// os.CreateTemp writes mode 0600; the release binary must stay
		// executable after the swap.
		if err := os.Chmod(tmpPath, 0o755); err != nil {
			return fmt.Errorf("mark download executable: %w", err)
		}
	}
	if err := swap(tmpPath, target); err != nil {
		return fmt.Errorf("replace binary: %w", err)
	}
	return nil
}

// countingReader reports download progress while copying.
type countingReader struct {
	reader     io.Reader
	total      int64
	downloaded int64
	onProgress func(downloaded, total int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	if n > 0 {
		c.downloaded += int64(n)
		if c.onProgress != nil {
			c.onProgress(c.downloaded, c.total)
		}
	}
	return n, err
}

// swap atomically moves new onto target, rolling back on failure.
func swap(newPath, target string) error {
	backup := target + ".old"
	_ = os.Remove(backup) // stale backup from a previous update
	if runtime.GOOS == "windows" {
		// A running executable can be renamed on Windows; the new file
		// then takes the original name.
		if err := os.Rename(target, backup); err != nil {
			if !os.IsNotExist(err) {
				return fmt.Errorf("move current binary aside: %w", err)
			}
		}
		if err := os.Rename(newPath, target); err != nil {
			if _, statErr := os.Stat(backup); statErr == nil {
				if rollbackErr := os.Rename(backup, target); rollbackErr != nil {
					return fmt.Errorf("move new binary into place: %v; rollback also failed, live binary is at %s: %w", err, backup, rollbackErr)
				}
			}
			return err
		}
		return nil
	}
	return os.Rename(newPath, target)
}

// compareVersions compares two dotted release versions ("1.2.3").
// Returns -1, 0 or 1. Prerelease suffixes are not part of v1.
func compareVersions(a, b string) int {
	ap := parseVersion(a)
	bp := parseVersion(b)
	for index := 0; index < 3; index++ {
		if ap[index] != bp[index] {
			if ap[index] < bp[index] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parseVersion(value string) [3]int {
	trimmed := strings.TrimPrefix(strings.TrimSpace(value), "v")
	parts := strings.SplitN(trimmed, ".", 3)
	result := [3]int{0, 0, 0}
	for index, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil || number < 0 {
			return [3]int{-1, -1, -1} // invalid: sorts lowest
		}
		result[index] = number
	}
	return result
}

func validVersion(value string) bool {
	return parseVersion(value) != [3]int{-1, -1, -1}
}

// SHA256Hex renders a payload hash for manifests and logs.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SignManifest signs the manifest JSON and returns the detached
// signature bytes (hex-encoded for the release channel). The signed
// bytes are exactly what Check verifies.
func SignManifest(priv ed25519.PrivateKey, manifest *Manifest) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("invalid private key size")
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(ed25519.Sign(priv, body)), nil
}

// GenerateSigningKey creates a keystore entry for CI/release tooling.
func GenerateSigningKey() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	return public, private, nil
}
