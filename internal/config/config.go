package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gide/internal/keymap"
	"gide/internal/spring"
	"gide/internal/syntax"
)

type Config struct {
	Theme          string            `json:"theme"`
	ThemeColors    map[string]string `json:"themeColors,omitempty"`
	RecentProjects []string          `json:"recentProjects"`
	// RemoteProjects lists project paths previously opened in remote mode
	// (`gide --remote`). It is the connection-info record for remote
	// development (P3-3): reopening one of these paths spawns a gide-server
	// child instead of a local session. Old configurations simply lack the
	// field and load as empty (no migration needed).
	RemoteProjects   []string                      `json:"remoteProjects,omitempty"`
	Keymap           map[string]string             `json:"keymap"`
	RunConfigs       map[string][]spring.RunConfig `json:"runConfigs"`
	Language         string                        `json:"language,omitempty"`
	Modules          map[string]bool               `json:"modules,omitempty"`
	FirstRunComplete bool                          `json:"firstRunComplete"`
}

type Store interface {
	Load(context.Context) (Config, error)
	Save(context.Context, Config) error
}

type JSONStore struct {
	mu         sync.Mutex
	path       string
	keymapPath string
}

func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate user configuration directory: %w", err)
	}
	return filepath.Join(home, ".gide", "config.json"), nil
}

func NewJSONStore(path string) *JSONStore {
	return &JSONStore{path: path, keymapPath: filepath.Join(filepath.Dir(path), "keymap.json")}
}

func Defaults() Config {
	return Config{
		Theme:          "Dark",
		RecentProjects: []string{},
		Keymap:         map[string]string{},
		RunConfigs:     map[string][]spring.RunConfig{},
		Language:       "en",
		Modules:        defaultModules(),
	}
}

// defaultModules returns the module enable flags (all on by default).
func defaultModules() map[string]bool {
	return map[string]bool{
		"terminal": true,
		"git":      true,
		"jdtls":    true,
	}
}

func (s *JSONStore) Load(ctx context.Context) (Config, error) {
	if err := ctx.Err(); err != nil {
		return Defaults(), err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	config := Defaults()
	configErr := readJSON(s.path, &config)
	if errors.Is(configErr, os.ErrNotExist) {
		configErr = nil
	}
	keymap := make(map[string]string)
	keymapErr := readJSON(s.keymapPath, &keymap)
	if errors.Is(keymapErr, os.ErrNotExist) {
		keymapErr = nil
	}
	config.Keymap = keymap
	if configErr != nil {
		config = Defaults()
	}
	if keymapErr != nil {
		keymap = map[string]string{}
	}
	config.Keymap = keymap
	if err := config.normalize(); err != nil {
		return Defaults(), errors.Join(configErr, err)
	}
	return config, errors.Join(configErr, keymapErr)
}

func (s *JSONStore) Save(ctx context.Context, config Config) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(ctx, config)
}

func (s *JSONStore) Update(ctx context.Context, update func(*Config) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	config := Defaults()
	configErr := readJSON(s.path, &config)
	if errors.Is(configErr, os.ErrNotExist) {
		configErr = nil
	}
	keymap := map[string]string{}
	keymapErr := readJSON(s.keymapPath, &keymap)
	if errors.Is(keymapErr, os.ErrNotExist) {
		keymapErr = nil
	}
	if configErr != nil || keymapErr != nil {
		return errors.Join(configErr, keymapErr, errors.New("repair invalid configuration before updating"))
	}
	config.Keymap = keymap
	if err := update(&config); err != nil {
		return err
	}
	return s.save(ctx, config)
}

func (s *JSONStore) save(ctx context.Context, config Config) error {
	config = config.clone()
	if err := config.normalize(); err != nil {
		return err
	}
	keymap := config.Keymap
	config.Keymap = nil
	if err := writeJSON(ctx, s.path, config); err != nil {
		return err
	}
	return writeJSON(ctx, s.keymapPath, keymap)
}

func readJSON(path string, target any) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(content, target); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func writeJSON(ctx context.Context, path string, value any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	content, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	content = append(content, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create configuration directory: %w", err)
	}
	file, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return fmt.Errorf("create configuration file: %w", err)
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return fmt.Errorf("secure configuration file: %w", err)
	}
	if _, err := file.Write(content); err != nil {
		file.Close()
		return fmt.Errorf("write configuration file: %w", err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("sync configuration file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close configuration file: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("replace configuration file: %w", err)
	}
	return nil
}

func (c *Config) normalize() error {
	c.Theme = strings.TrimSpace(c.Theme)
	if c.Theme == "" {
		c.Theme = "Dark"
	}
	if _, _, err := syntax.Resolve(c.Theme, c.ThemeColors); err != nil {
		return err
	}
	if c.ThemeColors == nil {
		c.ThemeColors = map[string]string{}
	}
	if c.Keymap == nil {
		c.Keymap = map[string]string{}
	}
	if c.Language == "" {
		c.Language = "en"
	}
	if c.Modules == nil {
		c.Modules = defaultModules()
	} else {
		for name, enabled := range defaultModules() {
			if _, ok := c.Modules[name]; !ok {
				c.Modules[name] = enabled
			}
		}
	}
	if c.RunConfigs == nil {
		c.RunConfigs = map[string][]spring.RunConfig{}
	}
	if c.RecentProjects == nil {
		c.RecentProjects = []string{}
	}
	if c.RemoteProjects == nil {
		c.RemoteProjects = []string{}
	}
	if _, err := keymap.Resolve(c.Keymap); err != nil {
		return err
	}
	seen := make(map[string]bool, len(c.RecentProjects))
	recent := make([]string, 0, len(c.RecentProjects))
	for _, path := range c.RecentProjects {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		recent = append(recent, path)
	}
	c.RecentProjects = recent
	seenRemote := make(map[string]bool, len(c.RemoteProjects))
	remote := make([]string, 0, len(c.RemoteProjects))
	for _, path := range c.RemoteProjects {
		if path == "" || seenRemote[path] {
			continue
		}
		seenRemote[path] = true
		remote = append(remote, path)
	}
	// A path marked remote that is no longer recent cannot be reopened via
	// the UI; keep only entries that are still recent.
	keptRemote := make([]string, 0, len(remote))
	for _, path := range remote {
		if seen[path] {
			keptRemote = append(keptRemote, path)
		}
	}
	c.RemoteProjects = keptRemote
	for project, configs := range c.RunConfigs {
		for index := range configs {
			configs[index].Name = strings.TrimSpace(configs[index].Name)
			configs[index].MainClass = strings.TrimSpace(configs[index].MainClass)
			if configs[index].Environment == nil {
				configs[index].Environment = map[string]string{}
			}
			if err := configs[index].Validate(); err != nil {
				return fmt.Errorf("run configurations for %s: %w", project, err)
			}
		}
		c.RunConfigs[project] = configs
	}
	return nil
}

func (c Config) clone() Config {
	c.Keymap = cloneMap(c.Keymap)
	c.ThemeColors = cloneMap(c.ThemeColors)
	c.RecentProjects = append([]string{}, c.RecentProjects...)
	c.RemoteProjects = append([]string{}, c.RemoteProjects...)
	runConfigs := c.RunConfigs
	c.RunConfigs = make(map[string][]spring.RunConfig, len(runConfigs))
	for project, configs := range runConfigs {
		copied := make([]spring.RunConfig, len(configs))
		copy(copied, configs)
		for index := range copied {
			copied[index].Profiles = append([]string(nil), copied[index].Profiles...)
			copied[index].JVMArguments = append([]string(nil), copied[index].JVMArguments...)
			copied[index].Environment = cloneMap(copied[index].Environment)
		}
		c.RunConfigs[project] = copied
	}
	return c
}

func cloneMap[T any](values map[string]T) map[string]T {
	copy := make(map[string]T, len(values))
	for key, value := range values {
		copy[key] = value
	}
	return copy
}

func AddRecent(config Config, project string) Config {
	recent := []string{project}
	seen := map[string]bool{project: true}
	for _, path := range config.RecentProjects {
		if path == "" || seen[path] {
			continue
		}
		recent = append(recent, path)
		seen[path] = true
		if len(recent) == 10 {
			break
		}
	}
	config.RecentProjects = recent
	return config
}

func AddRemote(config Config, project string) Config {
	config = AddRecent(config, project)
	remote := []string{project}
	seen := map[string]bool{project: true}
	for _, path := range config.RemoteProjects {
		if path == "" || seen[path] {
			continue
		}
		remote = append(remote, path)
		seen[path] = true
		if len(remote) == 10 {
			break
		}
	}
	config.RemoteProjects = remote
	return config
}

// IsRemote reports whether project was previously opened in remote mode
// (the connection-info record for remote development, P3-3).
func (c Config) IsRemote(project string) bool {
	for _, path := range c.RemoteProjects {
		if path == project {
			return true
		}
	}
	return false
}

type RunConfigStore struct {
	store   Store
	project string
}

func NewRunConfigStore(store Store, project string) *RunConfigStore {
	return &RunConfigStore{store: store, project: filepath.Clean(project)}
}

func (s *RunConfigStore) Load(ctx context.Context) ([]spring.RunConfig, error) {
	config, err := s.store.Load(ctx)
	if err != nil {
		return nil, err
	}
	return append([]spring.RunConfig(nil), config.RunConfigs[s.project]...), nil
}

func (s *RunConfigStore) Save(ctx context.Context, configs []spring.RunConfig) error {
	if updater, ok := s.store.(interface {
		Update(context.Context, func(*Config) error) error
	}); ok {
		return updater.Update(ctx, func(config *Config) error {
			if config.RunConfigs == nil {
				config.RunConfigs = make(map[string][]spring.RunConfig)
			}
			config.RunConfigs[s.project] = append([]spring.RunConfig(nil), configs...)
			return nil
		})
	}
	loaded, err := s.store.Load(ctx)
	if err != nil {
		return err
	}
	if loaded.RunConfigs == nil {
		loaded.RunConfigs = make(map[string][]spring.RunConfig)
	}
	loaded.RunConfigs[s.project] = append([]spring.RunConfig(nil), configs...)
	return s.store.Save(ctx, loaded)
}
