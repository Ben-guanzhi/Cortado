package spring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type ConfigStore interface {
	Load(ctx context.Context) ([]RunConfig, error)
	Save(ctx context.Context, configs []RunConfig) error
}

type jsonConfigStore struct {
	path string
}

func NewJSONConfigStore(path string) ConfigStore {
	return &jsonConfigStore{path: path}
}

func (s *jsonConfigStore) Load(ctx context.Context) ([]RunConfig, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	content, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load run configurations: %w", err)
	}
	var configs []RunConfig
	if err := json.Unmarshal(content, &configs); err != nil {
		return nil, fmt.Errorf("parse run configurations: %w", err)
	}
	for index := range configs {
		configs[index].normalize()
		if err := configs[index].Validate(); err != nil {
			return nil, fmt.Errorf("run configuration %d: %w", index+1, err)
		}
	}
	return configs, nil
}

func (s *jsonConfigStore) Save(ctx context.Context, configs []RunConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for index := range configs {
		configs[index].normalize()
		if err := configs[index].Validate(); err != nil {
			return fmt.Errorf("run configuration %d: %w", index+1, err)
		}
	}
	content, err := json.MarshalIndent(configs, "", "  ")
	if err != nil {
		return fmt.Errorf("encode run configurations: %w", err)
	}
	content = append(content, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create run configuration directory: %w", err)
	}
	file, err := os.CreateTemp(dir, ".run-configs-*")
	if err != nil {
		return fmt.Errorf("create run configurations: %w", err)
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return fmt.Errorf("secure run configurations: %w", err)
	}
	if _, err := file.Write(content); err != nil {
		file.Close()
		return fmt.Errorf("write run configurations: %w", err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("sync run configurations: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close run configurations: %w", err)
	}
	if err := os.Rename(tempPath, s.path); err != nil {
		return fmt.Errorf("replace run configurations: %w", err)
	}
	return nil
}

func (c *RunConfig) normalize() {
	c.Name = strings.TrimSpace(c.Name)
	c.MainClass = strings.TrimSpace(c.MainClass)
	c.Profiles = cleanList(c.Profiles)
	c.JVMArguments = cleanList(c.JVMArguments)
	if c.Environment == nil {
		c.Environment = make(map[string]string)
	}
	for key, value := range c.Environment {
		trimmed := strings.TrimSpace(key)
		if trimmed != key {
			delete(c.Environment, key)
			c.Environment[trimmed] = value
		}
	}
}

func (c RunConfig) Validate() error {
	if c.Name == "" {
		return errors.New("name is required")
	}
	if c.MainClass == "" {
		return errors.New("main class is required")
	}
	for key, value := range c.Environment {
		if strings.TrimSpace(key) == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, '\x00') {
			return fmt.Errorf("invalid environment variable %q", key)
		}
	}
	return nil
}

func cleanList(values []string) []string {
	var result []string
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			result = append(result, value)
		}
	}
	return result
}
