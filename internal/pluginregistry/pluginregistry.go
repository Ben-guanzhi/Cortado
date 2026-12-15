// Package pluginregistry loads the process-external extension registry
// declared by `.gide/extensions.json` (project level) and
// `~/.gide/extensions.json` (user level). Cortado spawns only commands
// whitelisted by these files; a repository never executes arbitrary code
// (P4-2, ADR-0011).
//
// On-disk shape:
//
//	{"extensions": {"name": {"command": "npx", "args": ["-y", "pkg"]}}}
package pluginregistry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// Extension is one registered process-external plugin. Env values may hold
// secrets; consumers must not log them.
type Extension struct {
	Name    string            `json:"-"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// file is the on-disk shape.
type file struct {
	Extensions map[string]Extension `json:"extensions"`
}

// namePattern keeps names usable as plugin identifiers.
var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// envKeyPattern bounds environment variable names.
var envKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// maxExtensions bounds one registry (both levels combined).
const maxExtensions = 16

// maxArgLength bounds one argument (pathological JSON abuse).
const maxArgLength = 4096

// maxRegistryBytes caps one registry file before it is parsed.
const maxRegistryBytes = 1 << 20

// ProjectFilePath returns the project-level registry path for a root.
func ProjectFilePath(root string) string {
	return filepath.Join(root, ".gide", "extensions.json")
}

// UserFilePath returns the user-level registry path (~/.gide/extensions.json).
func UserFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home directory: %w", err)
	}
	return filepath.Join(home, ".gide", "extensions.json"), nil
}

// Load merges the user-level and project-level registries. Project entries
// override user entries with the same name. A missing file contributes
// nothing; a malformed file is an error (never silently ignored).
func Load(root string) ([]Extension, error) {
	userPath, err := UserFilePath()
	if err != nil {
		return nil, err
	}
	merged, err := loadFile(userPath, "user")
	if err != nil {
		return nil, err
	}
	if merged == nil {
		merged = make(map[string]Extension)
	}
	projectPath := ProjectFilePath(root)
	project, err := loadFile(projectPath, "project")
	if err != nil {
		return nil, err
	}
	for _, extension := range project {
		merged[extension.Name] = extension
	}
	if len(merged) > maxExtensions {
		return nil, fmt.Errorf("at most %d extensions across both levels", maxExtensions)
	}
	extensions := make([]Extension, 0, len(merged))
	for _, extension := range merged {
		extensions = append(extensions, extension)
	}
	return extensions, nil
}

// loadFile reads one registry file into a name -> extension map.
func loadFile(path, level string) (map[string]Extension, error) {
	if stat, err := os.Stat(path); err == nil && stat.Size() > maxRegistryBytes {
		return nil, fmt.Errorf("parse %s: registry file exceeds %d bytes", path, maxRegistryBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var parsed file
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	extensions := make(map[string]Extension, len(parsed.Extensions))
	for name, extension := range parsed.Extensions {
		extension.Name = name
		if err := validate(&extension, path); err != nil {
			return nil, err
		}
		extensions[name] = extension
	}
	return extensions, nil
}

// validate checks one entry against the v1 whitelist: a spawnable command
// with bounded payloads. Extensions are executed by the host, so there is
// no transport field to reject: entries must be stdio sidecars.
func validate(extension *Extension, path string) error {
	if !namePattern.MatchString(extension.Name) {
		return fmt.Errorf("%s: extensions[%q]: name must match [a-z0-9][a-z0-9._-]{0,63}", path, extension.Name)
	}
	if extension.Command == "" {
		return fmt.Errorf("%s: extensions[%q]: command is required", path, extension.Name)
	}
	if len(extension.Command) > maxArgLength {
		return fmt.Errorf("%s: extensions[%q]: command exceeds %d bytes", path, extension.Name, maxArgLength)
	}
	if len(extension.Args) > 64 {
		return fmt.Errorf("%s: extensions[%q]: at most 64 arguments", path, extension.Name)
	}
	for _, arg := range extension.Args {
		if len(arg) > maxArgLength {
			return fmt.Errorf("%s: extensions[%q]: argument exceeds %d bytes", path, extension.Name, maxArgLength)
		}
	}
	if len(extension.Env) > 32 {
		return fmt.Errorf("%s: extensions[%q]: at most 32 environment entries", path, extension.Name)
	}
	for key, value := range extension.Env {
		if !envKeyPattern.MatchString(key) {
			return fmt.Errorf("%s: extensions[%q]: environment key %q must match [A-Za-z0-9_]+", path, extension.Name, key)
		}
		if len(value) > 8192 {
			return fmt.Errorf("%s: extensions[%q]: environment value for %q exceeds 8192 bytes", path, extension.Name, key)
		}
	}
	return nil
}
