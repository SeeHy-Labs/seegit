// Package config manages persistent TOML configuration, recent repository
// history, and optional API token storage via the OS keyring.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	// DefaultAppName is the working placeholder application name (pending D1 rename).
	DefaultAppName = "seegit"

	// DefaultTheme is the default TUI palette name.
	DefaultTheme = "Catppuccin Mocha"

	// DefaultCacheMaxBytes is the default on-disk clone cache limit (1 GiB).
	DefaultCacheMaxBytes int64 = 1 << 30

	// MaxRecentRepos is the maximum number of entries retained in RecentRepos.
	MaxRecentRepos = 20

	// DefaultUpdateCheckInterval is the default cadence between automatic update checks.
	DefaultUpdateCheckInterval = 24 * time.Hour
)

// Config holds user-level settings persisted as TOML.
type Config struct {
	Theme            string   `toml:"theme"`
	CacheMaxBytes    int64    `toml:"cache_max_bytes"`
	RecentRepos      []string `toml:"recent_repos"`
	AutoCheckUpdates *bool    `toml:"auto_check_updates,omitempty"`
	LastUpdateCheck  string   `toml:"last_update_check,omitempty"`
	UpdateRepo       string   `toml:"update_repo,omitempty"`
}

// Default returns a Config populated with default values.
func Default() Config {
	return Config{
		Theme:         DefaultTheme,
		CacheMaxBytes: DefaultCacheMaxBytes,
	}
}

// DefaultPath returns the default TOML config file path for appName.
// If appName is empty, DefaultAppName ("seegit") is used.
// When XDG_CONFIG_HOME is set, it returns $XDG_CONFIG_HOME/<appName>/config.toml;
// otherwise it falls back to os.UserConfigDir()/<appName>/config.toml.
func DefaultPath(appName string) (string, error) {
	name := strings.TrimSpace(appName)
	if name == "" {
		name = DefaultAppName
	}

	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, name, "config.toml"), nil
	}

	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(base, name, "config.toml"), nil
}

// Load reads and decodes the TOML config file at path.
// If the file does not exist, Default() is returned with a nil error.
// Missing or zero fields are populated with defaults.
func Load(path string) (Config, error) {
	if strings.TrimSpace(path) == "" {
		return Config{}, errors.New("config path must not be empty")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Default(), nil
		}
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}

	var cfg Config
	if _, err := toml.Decode(string(data), &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %q: %w", path, err)
	}

	applyDefaults(&cfg)
	return cfg, nil
}

// Save atomically writes cfg as TOML to path.
// Parent directories are created with 0700 permissions and the config file is
// written with 0600 permissions via a temporary file in the same directory.
func Save(path string, cfg Config) (retErr error) {
	if strings.TrimSpace(path) == "" {
		return errors.New("config path must not be empty")
	}

	applyDefaults(&cfg)

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir %q: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".config-*.toml.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp config file: %w", err)
	}

	if err := toml.NewEncoder(tmp).Encode(cfg); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("encode config: %w", err)
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config file: %w", err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config file: %w", err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace config %q: %w", path, err)
	}
	cleanup = false
	return nil
}

// AddRecent trims repoURL, deduplicates it from c.RecentRepos, prepends it to
// maintain MRU order, and caps the list at MaxRecentRepos.
func (c *Config) AddRecent(repoURL string) {
	u := strings.TrimSpace(repoURL)
	if u == "" {
		return
	}

	next := make([]string, 0, min(len(c.RecentRepos)+1, MaxRecentRepos))
	next = append(next, u)
	for _, existing := range c.RecentRepos {
		trimmed := strings.TrimSpace(existing)
		if trimmed == "" || trimmed == u {
			continue
		}
		if len(next) >= MaxRecentRepos {
			break
		}
		next = append(next, trimmed)
	}
	c.RecentRepos = next
}

// ShouldAutoCheckUpdates reports whether background update checks are enabled.
// When AutoCheckUpdates is unset (nil), automatic checks default to enabled.
func (c Config) ShouldAutoCheckUpdates() bool {
	if c.AutoCheckUpdates == nil {
		return true
	}
	return *c.AutoCheckUpdates
}

// SetAutoCheckUpdates explicitly sets whether background update checks are enabled.
func (c *Config) SetAutoCheckUpdates(enabled bool) {
	if c == nil {
		return
	}
	v := enabled
	c.AutoCheckUpdates = &v
}

// IsUpdateCheckDue reports whether interval has elapsed since LastUpdateCheck.
// When interval <= 0, DefaultUpdateCheckInterval (24 hours) is used.
// Missing or unparseable timestamps return true so a check can run.
func (c Config) IsUpdateCheckDue(now time.Time, interval time.Duration) bool {
	if interval <= 0 {
		interval = DefaultUpdateCheckInterval
	}
	raw := strings.TrimSpace(c.LastUpdateCheck)
	if raw == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return true
	}
	return now.Sub(t) >= interval
}

func applyDefaults(cfg *Config) {
	if strings.TrimSpace(cfg.Theme) == "" {
		cfg.Theme = DefaultTheme
	}
	if cfg.CacheMaxBytes <= 0 {
		cfg.CacheMaxBytes = DefaultCacheMaxBytes
	}
	cfg.LastUpdateCheck = strings.TrimSpace(cfg.LastUpdateCheck)
	cfg.UpdateRepo = strings.TrimSpace(cfg.UpdateRepo)
	if len(cfg.RecentRepos) > 0 {
		seen := make(map[string]struct{}, len(cfg.RecentRepos))
		cleaned := make([]string, 0, min(len(cfg.RecentRepos), MaxRecentRepos))
		for _, r := range cfg.RecentRepos {
			u := strings.TrimSpace(r)
			if u == "" {
				continue
			}
			if _, dup := seen[u]; dup {
				continue
			}
			seen[u] = struct{}{}
			cleaned = append(cleaned, u)
			if len(cleaned) >= MaxRecentRepos {
				break
			}
		}
		cfg.RecentRepos = cleaned
	}
}
