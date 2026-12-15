package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"gide/internal/update"
)

// runUpdate implements `gide update`: check the signed release manifest,
// download and verify the new binary, and swap it in atomically (P4-1,
// ADR-0010). The swap replaces the running executable, so the command
// prints a restart hint instead of exec-ing itself. Everything is
// verified before the running binary is touched: a bad signature or hash
// aborts cleanly.
func runUpdate(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	checkOnly := fs.Bool("check", false, "only report whether an update is available")
	target := fs.String("target", "", "binary to replace (default: the running executable)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	executable := *target
	if executable == "" {
		resolved, err := os.Executable()
		if err != nil {
			return fmt.Errorf("locate running executable: %w", err)
		}
		executable = resolved
	}

	cfg := update.Config{}
	if key := os.Getenv("GIDE_UPDATE_PUBKEY"); key != "" {
		decoded, err := hex.DecodeString(key)
		if err != nil {
			return errors.New("GIDE_UPDATE_PUBKEY is not valid hex")
		}
		if len(decoded) != 32 {
			return errors.New("GIDE_UPDATE_PUBKEY must decode to 32 bytes (ed25519 public key)")
		}
		cfg.PublicKey = decoded
	}
	if base := os.Getenv("GIDE_UPDATE_URL"); base != "" {
		cfg.BaseURL = base
	}

	release, err := update.Check(ctx, version, cfg)
	if err != nil {
		return err
	}
	if release == nil {
		fmt.Fprintf(stdout, "gide %s is up to date\n", version)
		return nil
	}
	fmt.Fprintf(stdout, "update available: %s -> %s\n", version, release.Manifest.Version)
	if *checkOnly {
		return nil
	}
	fmt.Fprint(os.Stderr, "proceed with the update? [y/N] ")
	if !confirm(os.Stdin) {
		fmt.Fprintln(stdout, "update skipped")
		return nil
	}
	lastReport := int64(-1)
	progress := func(downloaded, total int64) {
		if total <= 0 {
			return
		}
		// Throttle: report at most every ~1% of the download.
		threshold := total / 100
		if threshold < 512*1024 {
			threshold = 512 * 1024
		}
		if downloaded-lastReport >= threshold || downloaded >= total {
			lastReport = downloaded
			fmt.Fprintf(stdout, "\tdownloading %s / %s\n", humanBytes(downloaded), humanBytes(total))
		}
	}
	if err := update.Apply(ctx, release, executable, cfg, progress); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "updated %s; restart to run %s\n", executable, release.Manifest.Version)
	if notes := release.Manifest.Notes; notes != "" {
		fmt.Fprintf(stdout, "notes: %s\n", notes)
	}
	return nil
}

// confirm reads one line from reader and accepts y/Y/yes; EOF skips.
func confirm(reader io.Reader) bool {
	line, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// humanBytes renders a byte count for progress output.
func humanBytes(value int64) string {
	const unit = 1024
	if value < unit {
		return fmt.Sprintf("%dB", value)
	}
	div, exp := int64(unit), 0
	for n := value / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%cB", float64(value)/float64(div), "KMGTPE"[exp])
}
