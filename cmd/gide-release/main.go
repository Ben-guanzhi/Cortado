// Command gide-release produces the signed update-channel artifacts for
// Cortado (P4-1, ADR-0010): manifest.json (version/url/sha256) plus a
// detached Ed25519 manifest.sig over its exact bytes.
//
// The private key enters only through --privkey-hex or GIDE_RELEASE_PRIVKEY;
// it is never stored in the repository and never compiled into the shipped
// binary. The release flow is documented in RELEASE_CHECKLIST.md.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"gide/internal/update"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "manifest":
		err = runManifest(os.Args[2:])
	case "sign":
		err = runSign(os.Args[2:])
	case "keygen":
		err = runKeygen(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "gide-release: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: gide-release <command> [flags]

  manifest  write manifest.json for one platform binary
            --binary PATH --version X.Y.Z --url https://host/.../gide[.exe]
  sign      write manifest.sig for an existing manifest.json
            (key from --privkey-hex or GIDE_RELEASE_PRIVKEY)
  keygen    generate a signing key pair (keypair goes to stdout)`)
}

func runManifest(args []string) error {
	fs := flag.NewFlagSet("manifest", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	binary := fs.String("binary", "", "built binary to hash (required)")
	version := fs.String("version", "", "release version, e.g. 1.2.3 (required)")
	url := fs.String("url", "", "download URL of this binary (required)")
	out := fs.String("out", "manifest.json", "output manifest path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *binary == "" || *version == "" || *url == "" {
		return fmt.Errorf("--binary, --version and --url are required")
	}
	manifest, err := buildManifest(*binary, *version, *url)
	if err != nil {
		return err
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	if err := os.WriteFile(*out, body, 0o644); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	fmt.Fprintf(os.Stdout, "wrote %s (sha256 %s)\n", *out, manifest.SHA256)
	return nil
}

// buildManifest hashes one platform binary into a release manifest.
func buildManifest(binaryPath, version, downloadURL string) (update.Manifest, error) {
	data, err := os.ReadFile(binaryPath)
	if err != nil {
		return update.Manifest{}, fmt.Errorf("read binary: %w", err)
	}
	return update.Manifest{
		Version: version,
		URL:     downloadURL,
		SHA256:  update.SHA256Hex(data),
	}, nil
}

func runSign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	manifestPath := fs.String("manifest", "manifest.json", "manifest to sign (required)")
	out := fs.String("out", "manifest.sig", "output signature path")
	privHex := fs.String("privkey-hex", "", "ed25519 private key hex (default: GIDE_RELEASE_PRIVKEY)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	keyHex := *privHex
	if keyHex == "" {
		keyHex = os.Getenv("GIDE_RELEASE_PRIVKEY")
	}
	if keyHex == "" {
		return fmt.Errorf("private key required: --privkey-hex or GIDE_RELEASE_PRIVKEY")
	}
	priv, err := hex.DecodeString(keyHex)
	if err != nil {
		return fmt.Errorf("decode private key: %w", err)
	}
	if len(priv) != ed25519.PrivateKeySize {
		return fmt.Errorf("private key must be %d bytes, got %d", ed25519.PrivateKeySize, len(priv))
	}
	body, err := os.ReadFile(*manifestPath)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	var manifest update.Manifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return fmt.Errorf("decode manifest: %w", err)
	}
	signature, err := update.SignManifest(ed25519.PrivateKey(priv), &manifest)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, []byte(signature+"\n"), 0o600); err != nil {
		return fmt.Errorf("write signature: %w", err)
	}
	fmt.Fprintf(os.Stdout, "wrote %s\n", *out)
	return nil
}

func runKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	out := fs.String("out", "", "write the private key hex to FILE instead of stdout (0600)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "public-key-hex:  %s\n", hex.EncodeToString(public))
	fmt.Fprintf(os.Stdout, "private-key-hex: %s\n", hex.EncodeToString(private))
	if *out != "" {
		if err := os.WriteFile(*out, []byte(hex.EncodeToString(private)+"\n"), 0o600); err != nil {
			return fmt.Errorf("write key file: %w", err)
		}
		fmt.Fprintf(os.Stdout, "private key written to %s (keep offline)\n", *out)
	}
	return nil
}
