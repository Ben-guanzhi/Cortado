// Package runconfig loads and stores the project-shared Spring Boot run
// configuration file `.gide/run.json` (Winc .winc/run.json style: lives in
// the repository, is committed, and is shared by the whole team).
package runconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gide/internal/spring"
)

// File is the on-disk shape of .gide/run.json.
type File struct {
	RunConfigs []spring.RunConfig `json:"runConfigs"`
}

// ProjectFilePath returns the run configuration path for a project root.
func ProjectFilePath(root string) string {
	return filepath.Join(root, ".gide", "run.json")
}

// Load reads the project-shared run configuration. A missing file yields
// no configurations and no error; a malformed file is an error so the
// caller can surface it instead of silently ignoring a broken file.
func Load(root string) ([]spring.RunConfig, error) {
	path := ProjectFilePath(root)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var file File
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	for index, config := range file.RunConfigs {
		if err := config.Validate(); err != nil {
			return nil, fmt.Errorf("%s: runConfigs[%d]: %w", path, index, err)
		}
	}
	return file.RunConfigs, nil
}

// Write stores configurations into the project-shared file, creating the
// .gide directory when needed. The old file content is replaced.
func Write(root string, configs []spring.RunConfig) error {
	path := ProjectFilePath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s directory: %w", filepath.Dir(path), err)
	}
	data, err := json.MarshalIndent(File{RunConfigs: configs}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode run configurations: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
