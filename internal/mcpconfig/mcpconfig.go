// Package mcpconfig loads the read-only MCP tool registry declared by
// `.gide/mcp.json` (project level) and `~/.gide/mcp.json` (user level).
// Cortado itself never spawns these servers: the registry is consumed by
// AI assistants so external MCP tools can be discovered without Cortado
// embedding any MCP client (P4-3, ADR-0009).
//
// The on-disk format is the Claude Desktop stdio entry shape so existing
// MCP server configurations stay portable:
//
//	{"mcpServers": {"name": {"command": "npx", "args": ["-y", "pkg"], "env": {}}}}
package mcpconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// Server is one registered external MCP server (stdio transport only in
// v1). Env values may hold secrets; consumers must not log them. Level
// marks the source level ("user" or "project") so merged output can be
// trusted per level.
type Server struct {
	Name    string            `json:"-"`
	Level   string            `json:"-"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
}

// ErrHTTPUnsupported reports a server entry asking for a transport v1
// does not support; arrives as a documented minor extension.
var ErrHTTPUnsupported = errors.New("http transport is not supported by the .gide/mcp.json registry yet (stdio only)")

// file is the on-disk shape (Claude Desktop compatible).
type file struct {
	Servers map[string]Server `json:"mcpServers"`
}

// namePattern keeps names usable as tool prefixes and file names.
var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// envKeyPattern bounds environment variable names.
var envKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// maxServers bounds one registry (both levels combined).
const maxServers = 32

// maxRegistryBytes caps one registry file before it is parsed, so a
// hostile or accidental multi-hundred-MB file cannot exhaust memory in
// `gide mcp list`.
const maxRegistryBytes = 1 << 20

// maxCommandLength bounds the executable name.
const maxCommandLength = 4096

// maxEnvKeyLength bounds environment variable names (POSIX limit).
const maxEnvKeyLength = 255

// maxArgLength bounds one argument (pathological JSON abuse).
const maxArgLength = 4096

// ProjectFilePath returns the project-level registry path for a root.
func ProjectFilePath(root string) string {
	return filepath.Join(root, ".gide", "mcp.json")
}

// UserFilePath returns the user-level registry path (~/.gide/mcp.json).
func UserFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home directory: %w", err)
	}
	return filepath.Join(home, ".gide", "mcp.json"), nil
}

// Load merges the user-level and project-level registries. Project entries
// override user entries with the same name. A missing file contributes
// nothing; a malformed file is an error (never silently ignored).
func Load(root string) ([]Server, error) {
	userPath, err := UserFilePath()
	if err != nil {
		return nil, err
	}
	merged, err := loadFile(userPath, "user")
	if err != nil {
		return nil, err
	}
	if merged == nil {
		merged = make(map[string]Server)
	}
	projectPath := ProjectFilePath(root)
	project, err := loadFile(projectPath, "project")
	if err != nil {
		return nil, err
	}
	for _, server := range project {
		merged[server.Name] = server
	}
	if err := CheckRegistryCount(len(merged)); err != nil {
		return nil, err
	}
	servers := make([]Server, 0, len(merged))
	for _, server := range merged {
		servers = append(servers, server)
	}
	return servers, nil
}

// loadFile reads one registry file into a name -> server map.
func loadFile(path, level string) (map[string]Server, error) {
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
	servers := make(map[string]Server, len(parsed.Servers))
	for name, server := range parsed.Servers {
		server.Name = name
		server.Level = level
		if err := validate(&server, path, level); err != nil {
			return nil, err
		}
		servers[name] = server
	}
	return servers, nil
}

// validate checks one entry against the v1 whitelist: stdio only, sane
// names, bounded payloads. http entries are rejected with a typed error so
// the file author learns transport support arrives as a minor extension.
func validate(server *Server, path, level string) error {
	if !namePattern.MatchString(server.Name) {
		return fmt.Errorf("%s: mcpServers[%q]: name must match [A-Za-z0-9][A-Za-z0-9._-]{0,63}", path, server.Name)
	}
	if server.URL != "" {
		return fmt.Errorf("%s: mcpServers[%q]: %w", path, server.Name, ErrHTTPUnsupported)
	}
	if server.Command == "" {
		return fmt.Errorf("%s: mcpServers[%q]: command is required", path, server.Name)
	}
	if len(server.Command) > maxCommandLength {
		return fmt.Errorf("%s: mcpServers[%q]: command exceeds %d bytes", path, server.Name, maxCommandLength)
	}
	if len(server.Args) > 64 {
		return fmt.Errorf("%s: mcpServers[%q]: at most 64 arguments", path, server.Name)
	}
	for _, arg := range server.Args {
		if len(arg) > maxArgLength {
			return fmt.Errorf("%s: mcpServers[%q]: argument exceeds %d bytes", path, server.Name, maxArgLength)
		}
	}
	if len(server.Env) > 32 {
		return fmt.Errorf("%s: mcpServers[%q]: at most 32 environment entries", path, server.Name)
	}
	for key, value := range server.Env {
		if !envKeyPattern.MatchString(key) {
			return fmt.Errorf("%s: mcpServers[%q]: environment key %q must match [A-Za-z0-9_]+", path, server.Name, key)
		}
		if len(key) > maxEnvKeyLength {
			return fmt.Errorf("%s: mcpServers[%q]: environment key %q exceeds %d bytes", path, server.Name, key, maxEnvKeyLength)
		}
		if len(value) > 8192 {
			return fmt.Errorf("%s: mcpServers[%q]: environment value for %q exceeds 8192 bytes", path, server.Name, key)
		}
	}
	return nil
}

// CheckRegistryCount enforces the shared bound across both levels.
func CheckRegistryCount(count int) error {
	if count > maxServers {
		return fmt.Errorf("at most %d MCP servers across both levels", maxServers)
	}
	return nil
}
