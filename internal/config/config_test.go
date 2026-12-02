package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDefaultPath(t *testing.T) {
	t.Run("uses XDG_CONFIG_HOME when set", func(t *testing.T) {
		xdg := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", xdg)

		got, err := DefaultPath("")
		if err != nil {
			t.Fatalf("DefaultPath returned error: %v", err)
		}
		want := filepath.Join(xdg, DefaultAppName, "config.toml")
		if got != want {
			t.Fatalf("DefaultPath(\"\") = %q, want %q", got, want)
		}

		gotCustom, err := DefaultPath("custom-app")
		if err != nil {
			t.Fatalf("DefaultPath returned error: %v", err)
		}
		wantCustom := filepath.Join(xdg, "custom-app", "config.toml")
		if gotCustom != wantCustom {
			t.Fatalf("DefaultPath(\"custom-app\") = %q, want %q", gotCustom, wantCustom)
		}
	})

	t.Run("falls back to os.UserConfigDir when XDG_CONFIG_HOME is unset", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", "")

		base, err := os.UserConfigDir()
		if err != nil {
			t.Skipf("os.UserConfigDir unavailable in test env: %v", err)
		}

		got, err := DefaultPath("")
		if err != nil {
			t.Fatalf("DefaultPath returned error: %v", err)
		}
		want := filepath.Join(base, DefaultAppName, "config.toml")
		if got != want {
			t.Fatalf("DefaultPath(\"\") = %q, want %q", got, want)
		}

		gotWhitespace, err := DefaultPath("   ")
		if err != nil {
			t.Fatalf("DefaultPath(whitespace) returned error: %v", err)
		}
		if gotWhitespace != want {
			t.Fatalf("DefaultPath(\"   \") = %q, want %q", gotWhitespace, want)
		}

		gotCustom, err := DefaultPath("renamed-seegit")
		if err != nil {
			t.Fatalf("DefaultPath(renamed-seegit) returned error: %v", err)
		}
		wantCustom := filepath.Join(base, "renamed-seegit", "config.toml")
		if gotCustom != wantCustom {
			t.Fatalf("DefaultPath(\"renamed-seegit\") = %q, want %q", gotCustom, wantCustom)
		}
	})

	t.Run("returns error when user config dir cannot be resolved on linux", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("linux-specific env fallback test")
		}
		t.Setenv("XDG_CONFIG_HOME", "")
		t.Setenv("HOME", "")

		if _, err := DefaultPath(""); err == nil {
			t.Fatal("expected error when both XDG_CONFIG_HOME and HOME are empty")
		}
	})
}

func TestLoadMissingFileReturnsDefaults(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nonexistent", "config.toml")

	cfg, err := Load(missing)
	if err != nil {
		t.Fatalf("Load(missing) returned error: %v", err)
	}
	want := Default()
	if cfg.Theme != want.Theme {
		t.Errorf("Theme = %q, want %q", cfg.Theme, want.Theme)
	}
	if cfg.CacheMaxBytes != want.CacheMaxBytes {
		t.Errorf("CacheMaxBytes = %d, want %d", cfg.CacheMaxBytes, want.CacheMaxBytes)
	}
	if len(cfg.RecentRepos) != 0 {
		t.Errorf("RecentRepos = %v, want empty", cfg.RecentRepos)
	}
}

func TestLoadPartialAndInvalidTOML(t *testing.T) {
	t.Run("partial file fills zero defaults", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte("theme = \"Nord\"\n"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.Theme != "Nord" {
			t.Errorf("Theme = %q, want %q", cfg.Theme, "Nord")
		}
		if cfg.CacheMaxBytes != DefaultCacheMaxBytes {
			t.Errorf("CacheMaxBytes = %d, want %d", cfg.CacheMaxBytes, DefaultCacheMaxBytes)
		}
	})

	t.Run("invalid TOML returns error", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "broken.toml")
		if err := os.WriteFile(path, []byte("theme = [unterminated\n"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		if _, err := Load(path); err == nil {
			t.Fatal("expected error for invalid TOML, got nil")
		}
	})

	t.Run("empty path returns error", func(t *testing.T) {
		if _, err := Load(""); err == nil {
			t.Fatal("expected error for empty path, got nil")
		}
		if err := Save("", Default()); err == nil {
			t.Fatal("expected error for Save with empty path, got nil")
		}
	})

	t.Run("read error when path is a directory", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := Load(dir); err == nil {
			t.Fatal("expected error when Load path is a directory, got nil")
		}
	})

	t.Run("save error when parent is an existing file or target is a non-empty dir", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Save(filepath.Join(blocker, "config.toml"), Default()); err == nil {
			t.Fatal("expected Save error when parent path is a file, got nil")
		}

		nonEmptyDir := filepath.Join(t.TempDir(), "existing-dir")
		if err := os.MkdirAll(nonEmptyDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(nonEmptyDir, "child"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Save(nonEmptyDir, Default()); err == nil {
			t.Fatal("expected Save error when target path is a non-empty directory, got nil")
		}
	})
}

func TestApplyDefaultsSanitization(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")

	// Build more than MaxRecentRepos entries with blanks, whitespace, and duplicates.
	rawRecent := []string{
		"   ",
		"  https://github.com/org/alpha  ",
		"https://github.com/org/alpha",
		"",
	}
	for i := 1; i <= MaxRecentRepos+5; i++ {
		rawRecent = append(rawRecent, fmt.Sprintf("https://github.com/org/repo-%02d", i))
	}

	dirty := Config{
		Theme:         "   ",
		CacheMaxBytes: -42,
		RecentRepos:   rawRecent,
	}

	if err := Save(path, dirty); err != nil {
		t.Fatalf("Save dirty config: %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load sanitized config: %v", err)
	}
	if loaded.Theme != DefaultTheme {
		t.Errorf("Theme = %q, want %q", loaded.Theme, DefaultTheme)
	}
	if loaded.CacheMaxBytes != DefaultCacheMaxBytes {
		t.Errorf("CacheMaxBytes = %d, want %d", loaded.CacheMaxBytes, DefaultCacheMaxBytes)
	}
	if len(loaded.RecentRepos) != MaxRecentRepos {
		t.Fatalf("len(RecentRepos) = %d, want %d", len(loaded.RecentRepos), MaxRecentRepos)
	}
	if loaded.RecentRepos[0] != "https://github.com/org/alpha" {
		t.Errorf("RecentRepos[0] = %q, want https://github.com/org/alpha", loaded.RecentRepos[0])
	}
	if loaded.RecentRepos[1] != "https://github.com/org/repo-01" {
		t.Errorf("RecentRepos[1] = %q, want https://github.com/org/repo-01", loaded.RecentRepos[1])
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "seegit")
	path := filepath.Join(dir, "config.toml")

	orig := Config{
		Theme:         "Tokyo Night",
		CacheMaxBytes: 512 << 20,
		RecentRepos: []string{
			"https://github.com/example/repo-a",
			"https://gitlab.com/example/repo-b",
		},
	}

	if err := Save(path, orig); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("Stat(dir): %v", err)
		}
		if perm := dirInfo.Mode().Perm(); perm != 0o700 {
			t.Errorf("config dir perm = %04o, want 0700", perm)
		}

		fileInfo, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat(path): %v", err)
		}
		if perm := fileInfo.Mode().Perm(); perm != 0o600 {
			t.Errorf("config file perm = %04o, want 0600", perm)
		}
	}

	// Ensure no leftover temp files remain after atomic rename.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.toml" {
		t.Errorf("unexpected files in config dir: %v", entries)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Theme != orig.Theme {
		t.Errorf("Theme = %q, want %q", loaded.Theme, orig.Theme)
	}
	if loaded.CacheMaxBytes != orig.CacheMaxBytes {
		t.Errorf("CacheMaxBytes = %d, want %d", loaded.CacheMaxBytes, orig.CacheMaxBytes)
	}
	if !slices.Equal(loaded.RecentRepos, orig.RecentRepos) {
		t.Errorf("RecentRepos = %v, want %v", loaded.RecentRepos, orig.RecentRepos)
	}
}

func TestAddRecent(t *testing.T) {
	cfg := Default()

	// Blank input is ignored.
	cfg.AddRecent("   ")
	if len(cfg.RecentRepos) != 0 {
		t.Fatalf("expected empty RecentRepos after blank input, got %v", cfg.RecentRepos)
	}

	// MRU ordering and trimming.
	cfg.AddRecent("  https://github.com/org/one  ")
	cfg.AddRecent("https://github.com/org/two")
	cfg.AddRecent("https://github.com/org/three")

	wantOrder := []string{
		"https://github.com/org/three",
		"https://github.com/org/two",
		"https://github.com/org/one",
	}
	if !slices.Equal(cfg.RecentRepos, wantOrder) {
		t.Fatalf("RecentRepos = %v, want %v", cfg.RecentRepos, wantOrder)
	}

	// Deduplication moves existing repo to front.
	cfg.AddRecent("https://github.com/org/one")
	wantDedup := []string{
		"https://github.com/org/one",
		"https://github.com/org/three",
		"https://github.com/org/two",
	}
	if !slices.Equal(cfg.RecentRepos, wantDedup) {
		t.Fatalf("after dedup RecentRepos = %v, want %v", cfg.RecentRepos, wantDedup)
	}

	// Cap at MaxRecentRepos (20), dropping the oldest entries.
	cfg = Default()
	for i := 1; i <= MaxRecentRepos+5; i++ {
		cfg.AddRecent(fmt.Sprintf("https://github.com/org/repo-%02d", i))
	}
	if len(cfg.RecentRepos) != MaxRecentRepos {
		t.Fatalf("len(RecentRepos) = %d, want %d", len(cfg.RecentRepos), MaxRecentRepos)
	}
	if cfg.RecentRepos[0] != fmt.Sprintf("https://github.com/org/repo-%02d", MaxRecentRepos+5) {
		t.Errorf("most recent = %q, want repo-%02d", cfg.RecentRepos[0], MaxRecentRepos+5)
	}
	if cfg.RecentRepos[MaxRecentRepos-1] != "https://github.com/org/repo-06" {
		t.Errorf("oldest retained = %q, want repo-06", cfg.RecentRepos[MaxRecentRepos-1])
	}
}

func TestAutoCheckUpdatesPersistenceAndLegacyCompat(t *testing.T) {
	t.Run("legacy TOML without update fields defaults auto-check to true", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		legacy := `theme = "Dracula"
cache_max_bytes = 268435456
recent_repos = ["https://github.com/example/repo-a"]
`
		if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load(legacy): %v", err)
		}
		if cfg.AutoCheckUpdates != nil {
			t.Errorf("AutoCheckUpdates = %v, want nil for omitted legacy field", *cfg.AutoCheckUpdates)
		}
		if !cfg.ShouldAutoCheckUpdates() {
			t.Error("ShouldAutoCheckUpdates() = false, want true when omitted")
		}
		if cfg.LastUpdateCheck != "" {
			t.Errorf("LastUpdateCheck = %q, want empty", cfg.LastUpdateCheck)
		}
		if cfg.UpdateRepo != "" {
			t.Errorf("UpdateRepo = %q, want empty", cfg.UpdateRepo)
		}
	})

	t.Run("SetAutoCheckUpdates(false) persists across Save and Load", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		cfg := Default()
		cfg.SetAutoCheckUpdates(false)
		if cfg.ShouldAutoCheckUpdates() {
			t.Fatal("ShouldAutoCheckUpdates() = true, want false after SetAutoCheckUpdates(false)")
		}

		if err := Save(path, cfg); err != nil {
			t.Fatalf("Save: %v", err)
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		if !strings.Contains(string(raw), "auto_check_updates = false") {
			t.Fatalf("saved TOML missing auto_check_updates = false:\n%s", string(raw))
		}

		loaded, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if loaded.AutoCheckUpdates == nil || *loaded.AutoCheckUpdates {
			t.Fatalf("loaded.AutoCheckUpdates = %v, want pointer to false", loaded.AutoCheckUpdates)
		}
		if loaded.ShouldAutoCheckUpdates() {
			t.Error("loaded.ShouldAutoCheckUpdates() = true, want false")
		}
	})

	t.Run("SetAutoCheckUpdates(true) persists across Save and Load", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		cfg := Default()
		cfg.SetAutoCheckUpdates(false)
		cfg.SetAutoCheckUpdates(true)
		if !cfg.ShouldAutoCheckUpdates() {
			t.Fatal("ShouldAutoCheckUpdates() = false, want true after SetAutoCheckUpdates(true)")
		}

		if err := Save(path, cfg); err != nil {
			t.Fatalf("Save: %v", err)
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		if !strings.Contains(string(raw), "auto_check_updates = true") {
			t.Fatalf("saved TOML missing auto_check_updates = true:\n%s", string(raw))
		}

		loaded, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if loaded.AutoCheckUpdates == nil || !*loaded.AutoCheckUpdates {
			t.Fatalf("loaded.AutoCheckUpdates = %v, want pointer to true", loaded.AutoCheckUpdates)
		}
		if !loaded.ShouldAutoCheckUpdates() {
			t.Error("loaded.ShouldAutoCheckUpdates() = false, want true")
		}
	})

	t.Run("unset update fields are omitted on Save and default cleanly", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		cfg := Default()
		if !cfg.ShouldAutoCheckUpdates() {
			t.Fatal("Default().ShouldAutoCheckUpdates() = false, want true")
		}

		if err := Save(path, cfg); err != nil {
			t.Fatalf("Save: %v", err)
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		content := string(raw)
		for _, omitted := range []string{"auto_check_updates", "last_update_check", "update_repo"} {
			if strings.Contains(content, omitted) {
				t.Errorf("saved TOML unexpectedly contained %q:\n%s", omitted, content)
			}
		}

		loaded, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if loaded.AutoCheckUpdates != nil {
			t.Errorf("loaded.AutoCheckUpdates = %v, want nil", *loaded.AutoCheckUpdates)
		}
		if !loaded.ShouldAutoCheckUpdates() {
			t.Error("loaded.ShouldAutoCheckUpdates() = false, want true")
		}
	})

	t.Run("SetAutoCheckUpdates on nil receiver is a no-op", func(t *testing.T) {
		var nilCfg *Config
		nilCfg.SetAutoCheckUpdates(true)
	})
}

func TestUpdateMetadataRoundTripAndTrimming(t *testing.T) {
	t.Run("UpdateRepo and LastUpdateCheck round-trip", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		orig := Default()
		orig.UpdateRepo = "example-org/example-repo"
		orig.LastUpdateCheck = "2026-12-01T12:00:00Z"

		if err := Save(path, orig); err != nil {
			t.Fatalf("Save: %v", err)
		}

		loaded, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if loaded.UpdateRepo != orig.UpdateRepo {
			t.Errorf("UpdateRepo = %q, want %q", loaded.UpdateRepo, orig.UpdateRepo)
		}
		if loaded.LastUpdateCheck != orig.LastUpdateCheck {
			t.Errorf("LastUpdateCheck = %q, want %q", loaded.LastUpdateCheck, orig.LastUpdateCheck)
		}
	})

	t.Run("Save trims surrounding whitespace and omits blank values", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		dirty := Default()
		dirty.UpdateRepo = "  \t example-org/example-repo \n "
		dirty.LastUpdateCheck = "  2026-12-01T12:34:56Z  "

		if err := Save(path, dirty); err != nil {
			t.Fatalf("Save: %v", err)
		}

		loaded, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if loaded.UpdateRepo != "example-org/example-repo" {
			t.Errorf("UpdateRepo = %q, want %q", loaded.UpdateRepo, "example-org/example-repo")
		}
		if loaded.LastUpdateCheck != "2026-12-01T12:34:56Z" {
			t.Errorf("LastUpdateCheck = %q, want %q", loaded.LastUpdateCheck, "2026-12-01T12:34:56Z")
		}

		blankPath := filepath.Join(t.TempDir(), "blank.toml")
		blank := Default()
		blank.UpdateRepo = "   \t  "
		blank.LastUpdateCheck = "  \n "
		if err := Save(blankPath, blank); err != nil {
			t.Fatalf("Save blank: %v", err)
		}
		raw, err := os.ReadFile(blankPath)
		if err != nil {
			t.Fatalf("ReadFile blank: %v", err)
		}
		if strings.Contains(string(raw), "update_repo") || strings.Contains(string(raw), "last_update_check") {
			t.Errorf("expected whitespace-only update fields to be omitted:\n%s", string(raw))
		}
	})

	t.Run("Load trims surrounding whitespace from TOML", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		raw := `theme = "Nord"
last_update_check = "  2026-12-01T15:30:00+02:00  "
update_repo = "  acme/seegit  "
`
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		loaded, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if loaded.LastUpdateCheck != "2026-12-01T15:30:00+02:00" {
			t.Errorf("LastUpdateCheck = %q, want %q", loaded.LastUpdateCheck, "2026-12-01T15:30:00+02:00")
		}
		if loaded.UpdateRepo != "acme/seegit" {
			t.Errorf("UpdateRepo = %q, want %q", loaded.UpdateRepo, "acme/seegit")
		}
	})
}

func TestIsUpdateCheckDue(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name            string
		lastUpdateCheck string
		interval        time.Duration
		want            bool
	}{
		{
			name:            "empty timestamp is due",
			lastUpdateCheck: "",
			interval:        24 * time.Hour,
			want:            true,
		},
		{
			name:            "whitespace-only timestamp is due",
			lastUpdateCheck: "   \t\n ",
			interval:        24 * time.Hour,
			want:            true,
		},
		{
			name:            "corrupt timestamp is due",
			lastUpdateCheck: "not-an-rfc3339-timestamp",
			interval:        24 * time.Hour,
			want:            true,
		},
		{
			name:            "date-only timestamp is due",
			lastUpdateCheck: "2026-12-01",
			interval:        24 * time.Hour,
			want:            true,
		},
		{
			name:            "less than 24h elapsed is not due",
			lastUpdateCheck: now.Add(-24*time.Hour + time.Second).Format(time.RFC3339),
			interval:        24 * time.Hour,
			want:            false,
		},
		{
			name:            "exactly 24h elapsed is due",
			lastUpdateCheck: now.Add(-24 * time.Hour).Format(time.RFC3339),
			interval:        24 * time.Hour,
			want:            true,
		},
		{
			name:            "more than 24h elapsed is due",
			lastUpdateCheck: now.Add(-24*time.Hour - time.Second).Format(time.RFC3339),
			interval:        24 * time.Hour,
			want:            true,
		},
		{
			name:            "future timestamp is not due",
			lastUpdateCheck: now.Add(time.Hour).Format(time.RFC3339),
			interval:        24 * time.Hour,
			want:            false,
		},
		{
			name:            "zero interval defaults to 24h when not elapsed",
			lastUpdateCheck: now.Add(-23 * time.Hour).Format(time.RFC3339),
			interval:        0,
			want:            false,
		},
		{
			name:            "zero interval defaults to 24h when exactly elapsed",
			lastUpdateCheck: now.Add(-24 * time.Hour).Format(time.RFC3339),
			interval:        0,
			want:            true,
		},
		{
			name:            "negative interval defaults to 24h when not elapsed",
			lastUpdateCheck: now.Add(-1 * time.Hour).Format(time.RFC3339),
			interval:        -5 * time.Minute,
			want:            false,
		},
		{
			name:            "negative interval defaults to 24h when elapsed",
			lastUpdateCheck: now.Add(-25 * time.Hour).Format(time.RFC3339),
			interval:        -5 * time.Minute,
			want:            true,
		},
		{
			name:            "custom positive interval not elapsed",
			lastUpdateCheck: now.Add(-30 * time.Minute).Format(time.RFC3339),
			interval:        time.Hour,
			want:            false,
		},
		{
			name:            "custom positive interval elapsed",
			lastUpdateCheck: now.Add(-time.Hour).Format(time.RFC3339),
			interval:        time.Hour,
			want:            true,
		},
		{
			name:            "trims whitespace and parses non-UTC offset",
			lastUpdateCheck: "  2026-12-01T14:00:00+02:00  ",
			interval:        24 * time.Hour,
			want:            true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{LastUpdateCheck: tc.lastUpdateCheck}
			if got := cfg.IsUpdateCheckDue(now, tc.interval); got != tc.want {
				t.Errorf("IsUpdateCheckDue(%v, %v) for %q = %v, want %v",
					now, tc.interval, tc.lastUpdateCheck, got, tc.want)
			}
		})
	}
}
