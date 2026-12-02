package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		name    string
		current string
		latest  string
		want    int
	}{
		{name: "dev vs release", current: "dev", latest: "v0.1.0", want: -1},
		{name: "dev vs bare release", current: "dev", latest: "0.1.0", want: -1},
		{name: "empty vs release", current: "", latest: "0.1.0", want: -1},
		{name: "dev vs dev", current: "dev", latest: "dev", want: 0},
		{name: "empty vs empty", current: "", latest: "", want: 0},
		{name: "dev vs empty", current: "dev", latest: "", want: 0},
		{name: "release vs dev", current: "0.1.0", latest: "dev", want: 1},
		{name: "v prefix equal", current: "v1.2.3", latest: "1.2.3", want: 0},
		{name: "uppercase V prefix equal", current: "V1.2.3", latest: "v1.2.3", want: 0},
		{name: "build metadata ignored", current: "1.2.3+build.1", latest: "1.2.3+build.99", want: 0},
		{name: "patch bump", current: "0.1.0", latest: "0.1.1", want: -1},
		{name: "minor multi-digit", current: "v0.2.0", latest: "v0.10.0", want: -1},
		{name: "major bump", current: "1.9.9", latest: "2.0.0", want: -1},
		{name: "current newer", current: "2.1.0", latest: "2.0.9", want: 1},
		{name: "prerelease next older than stable", current: "1.0.0-next", latest: "1.0.0", want: -1},
		{name: "stable newer than prerelease", current: "1.0.0", latest: "1.0.0-rc.1", want: 1},
		{name: "prerelease numeric vs alpha", current: "1.0.0-1", latest: "1.0.0-alpha", want: -1},
		{name: "prerelease numeric order", current: "1.0.0-alpha.2", latest: "1.0.0-alpha.10", want: -1},
		{name: "prerelease length precedence", current: "1.0.0-alpha", latest: "1.0.0-alpha.1", want: -1},
		{name: "prerelease alpha vs beta", current: "1.0.0-alpha.beta", latest: "1.0.0-beta", want: -1},
		{name: "two-part version normalized", current: "1.2", latest: "1.2.0", want: 0},
		{name: "invalid version non-update", current: "dev", latest: "not-a-version", want: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := CompareVersions(tc.current, tc.latest)
			if got != tc.want {
				t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.current, tc.latest, got, tc.want)
			}
		})
	}
}

func TestDetectInstallMethod(t *testing.T) {
	emptyEnv := func(string) string { return "" }
	noBins := func(string) (string, error) { return "", os.ErrNotExist }

	t.Run("appimage via env", func(t *testing.T) {
		env := func(k string) string {
			if k == "APPIMAGE" {
				return "/home/alice/Applications/seegit.AppImage"
			}
			return ""
		}
		got := DetectInstallMethod("/tmp/.mount_seegitXYZ/usr/bin/seegit", env, noBins)
		if got != InstallAppImage {
			t.Errorf("got %q, want %q", got, InstallAppImage)
		}
	})

	t.Run("homebrew cellar", func(t *testing.T) {
		got := DetectInstallMethod("/opt/homebrew/Cellar/seegit/0.2.0/bin/seegit", emptyEnv, noBins)
		if got != InstallHomebrew {
			t.Errorf("got %q, want %q", got, InstallHomebrew)
		}
	})

	t.Run("homebrew path", func(t *testing.T) {
		got := DetectInstallMethod("/opt/homebrew/bin/seegit", emptyEnv, noBins)
		if got != InstallHomebrew {
			t.Errorf("got %q, want %q", got, InstallHomebrew)
		}
	})

	t.Run("homebrew via symlink", func(t *testing.T) {
		dir := t.TempDir()
		cellarBin := filepath.Join(dir, "Cellar", "seegit", "0.2.0", "bin", "seegit")
		if err := os.MkdirAll(filepath.Dir(cellarBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cellarBin, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		linkBin := filepath.Join(dir, "seegit")
		if err := os.Symlink(cellarBin, linkBin); err != nil {
			t.Fatal(err)
		}
		got := DetectInstallMethod(linkBin, emptyEnv, noBins)
		if got != InstallHomebrew {
			t.Errorf("got %q, want %q", got, InstallHomebrew)
		}
	})

	t.Run("scoop windows backslash path", func(t *testing.T) {
		got := DetectInstallMethod(`C:\Users\alice\scoop\apps\seegit\current\seegit.exe`, emptyEnv, noBins)
		if got != InstallScoop {
			t.Errorf("got %q, want %q", got, InstallScoop)
		}
	})

	t.Run("scoop forward slash path", func(t *testing.T) {
		got := DetectInstallMethod("/c/Users/alice/scoop/apps/seegit/current/seegit.exe", emptyEnv, noBins)
		if got != InstallScoop {
			t.Errorf("got %q, want %q", got, InstallScoop)
		}
	})

	t.Run("winget windows backslash path", func(t *testing.T) {
		got := DetectInstallMethod(`C:\Users\alice\AppData\Local\Microsoft\WinGet\Packages\SeeHy.seegit_123\seegit.exe`, emptyEnv, noBins)
		if got != InstallWinget {
			t.Errorf("got %q, want %q", got, InstallWinget)
		}
	})

	t.Run("winget forward slash path", func(t *testing.T) {
		got := DetectInstallMethod("/c/Users/alice/AppData/Local/Microsoft/WinGet/Packages/SeeHy.seegit/seegit.exe", emptyEnv, noBins)
		if got != InstallWinget {
			t.Errorf("got %q, want %q", got, InstallWinget)
		}
	})

	t.Run("deb package owner", func(t *testing.T) {
		look := func(name string) (string, error) {
			if name == "dpkg" {
				return "/usr/bin/dpkg", nil
			}
			return "", os.ErrNotExist
		}
		probe := func(_ context.Context, bin string, args ...string) bool {
			return bin == "/usr/bin/dpkg" && len(args) == 2 && args[0] == "-S" && args[1] == "/usr/bin/seegit"
		}
		got := detectInstallMethodWithProbe("/usr/bin/seegit", emptyEnv, look, probe)
		if got != InstallDeb {
			t.Errorf("got %q, want %q", got, InstallDeb)
		}
	})

	t.Run("rpm package owner", func(t *testing.T) {
		look := func(name string) (string, error) {
			if name == "dpkg" {
				return "/usr/bin/dpkg", nil
			}
			if name == "rpm" {
				return "/usr/bin/rpm", nil
			}
			return "", os.ErrNotExist
		}
		probe := func(_ context.Context, bin string, args ...string) bool {
			return bin == "/usr/bin/rpm" && len(args) == 2 && args[0] == "-qf" && args[1] == "/usr/bin/seegit"
		}
		got := detectInstallMethodWithProbe("/usr/bin/seegit", emptyEnv, look, probe)
		if got != InstallRPM {
			t.Errorf("got %q, want %q", got, InstallRPM)
		}
	})

	t.Run("usr bin unowned falls back to standalone", func(t *testing.T) {
		look := func(name string) (string, error) {
			return "/usr/bin/" + name, nil
		}
		probe := func(context.Context, string, ...string) bool { return false }
		got := detectInstallMethodWithProbe("/usr/bin/seegit", emptyEnv, look, probe)
		if got != InstallStandalone {
			t.Errorf("got %q, want %q", got, InstallStandalone)
		}
	})

	t.Run("standalone fallback", func(t *testing.T) {
		got := DetectInstallMethod("/usr/local/bin/seegit", emptyEnv, noBins)
		if got != InstallStandalone {
			t.Errorf("got %q, want %q", got, InstallStandalone)
		}
	})
}

func TestCheckReleaseScenarios(t *testing.T) {
	ctx := context.Background()
	emptyEnv := func(string) string { return "" }
	noBins := func(string) (string, error) { return "", os.ErrNotExist }

	t.Run("update available", func(t *testing.T) {
		var gotAccept, gotUA string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/repos/SeeHy-Labs/seegit/releases/latest" {
				http.NotFound(w, r)
				return
			}
			gotAccept = r.Header.Get("Accept")
			gotUA = r.Header.Get("User-Agent")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     "v0.2.0",
				"html_url":     "https://github.com/SeeHy-Labs/seegit/releases/tag/v0.2.0",
				"body":         "Release notes body",
				"published_at": "2026-12-01T12:00:00Z",
				"assets": []map[string]string{
					{
						"name":                 "seegit_0.2.0_linux_amd64.tar.gz",
						"browser_download_url": "https://github.com/SeeHy-Labs/seegit/releases/download/v0.2.0/seegit_0.2.0_linux_amd64.tar.gz",
					},
					{
						"name":                 "checksums.txt",
						"browser_download_url": "https://github.com/SeeHy-Labs/seegit/releases/download/v0.2.0/checksums.txt",
					},
				},
			})
		}))
		defer srv.Close()

		cli := &Client{
			BaseURL:                srv.URL,
			GOOS:                   "linux",
			GOARCH:                 "amd64",
			ExecPath:               "/usr/local/bin/seegit",
			Getenv:                 emptyEnv,
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}

		info, err := cli.Check(ctx, "v0.1.0")
		if err != nil {
			t.Fatalf("Check error: %v", err)
		}
		if gotAccept != "application/vnd.github+json" {
			t.Errorf("Accept header = %q, want application/vnd.github+json", gotAccept)
		}
		if gotUA != "seegit" {
			t.Errorf("User-Agent header = %q, want seegit", gotUA)
		}
		if !info.UpdateAvailable {
			t.Errorf("UpdateAvailable = false, want true")
		}
		if info.LatestVersion != "v0.2.0" {
			t.Errorf("LatestVersion = %q, want v0.2.0", info.LatestVersion)
		}
		if info.AssetName != "seegit_0.2.0_linux_amd64.tar.gz" {
			t.Errorf("AssetName = %q, want seegit_0.2.0_linux_amd64.tar.gz", info.AssetName)
		}
		if info.ChecksumURL == "" || info.AssetURL == "" {
			t.Errorf("expected non-empty AssetURL and ChecksumURL: %+v", info)
		}
		if !info.SelfUpdatable || info.InstallMethod != InstallStandalone {
			t.Errorf("unexpected install state: SelfUpdatable=%v Method=%q", info.SelfUpdatable, info.InstallMethod)
		}
	})

	t.Run("already up-to-date", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.2.0",
				"html_url": "https://github.com/SeeHy-Labs/seegit/releases/tag/v0.2.0",
			})
		}))
		defer srv.Close()

		cli := &Client{
			BaseURL:                srv.URL,
			GOOS:                   "linux",
			GOARCH:                 "amd64",
			ExecPath:               "/usr/local/bin/seegit",
			Getenv:                 emptyEnv,
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		info, err := cli.Check(ctx, "0.2.0")
		if err != nil {
			t.Fatalf("Check error: %v", err)
		}
		if info.UpdateAvailable {
			t.Errorf("UpdateAvailable = true, want false")
		}
	})

	t.Run("private auth bearer header and api asset url", func(t *testing.T) {
		var gotAuth string
		var gotHost string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.3.0",
				"html_url": "https://github.com/SeeHy-Labs/seegit/releases/tag/v0.3.0",
				"assets": []map[string]string{
					{
						"name":                 "seegit_0.3.0_linux_amd64.tar.gz",
						"url":                  "http://" + r.Host + "/repos/SeeHy-Labs/seegit/releases/assets/101",
						"browser_download_url": "https://github.com/SeeHy-Labs/seegit/releases/download/v0.3.0/seegit_0.3.0_linux_amd64.tar.gz",
					},
					{
						"name":                 "checksums.txt",
						"url":                  "http://" + r.Host + "/repos/SeeHy-Labs/seegit/releases/assets/102",
						"browser_download_url": "https://github.com/SeeHy-Labs/seegit/releases/download/v0.3.0/checksums.txt",
					},
				},
			})
		}))
		defer srv.Close()

		cli := &Client{
			BaseURL:  srv.URL,
			GOOS:     "linux",
			GOARCH:   "amd64",
			ExecPath: "/usr/local/bin/seegit",
			Getenv:   emptyEnv,
			LookPath: noBins,
			TokenFn: func(_ context.Context, host string) string {
				gotHost = host
				return "synthetic-test-token-value"
			},
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		info, err := cli.Check(ctx, "0.1.0")
		if err != nil {
			t.Fatalf("Check error: %v", err)
		}
		if gotHost != "github.com" {
			t.Errorf("TokenFn host = %q, want github.com", gotHost)
		}
		if gotAuth != "Bearer synthetic-test-token-value" {
			t.Errorf("Authorization = %q, want Bearer synthetic-test-token-value", gotAuth)
		}
		if !strings.HasSuffix(info.AssetURL, "/releases/assets/101") {
			t.Errorf("AssetURL = %q, want API asset url for authenticated private repo", info.AssetURL)
		}
	})

	t.Run("404 maps to ErrNoRelease", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()

		cli := &Client{
			BaseURL:                srv.URL,
			ExecPath:               "/usr/local/bin/seegit",
			Getenv:                 emptyEnv,
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		_, err := cli.Check(ctx, "0.1.0")
		if !errors.Is(err, ErrNoRelease) {
			t.Fatalf("err = %v, want ErrNoRelease", err)
		}
	})

	t.Run("403 error redacts secrets", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"rate limit exceeded for https://user:secretpass@api.github.com and Bearer leakedtok"}`))
		}))
		defer srv.Close()

		cli := &Client{
			BaseURL:                srv.URL,
			ExecPath:               "/usr/local/bin/seegit",
			Getenv:                 emptyEnv,
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		_, err := cli.Check(ctx, "0.1.0")
		if err == nil {
			t.Fatal("expected error for HTTP 403")
		}
		msg := err.Error()
		if !strings.Contains(msg, "403") {
			t.Errorf("error %q missing HTTP 403", msg)
		}
		if strings.Contains(msg, "secretpass") || strings.Contains(msg, "leakedtok") {
			t.Errorf("error %q leaked unredacted secret", msg)
		}
	})

	t.Run("malformed JSON", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"tag_name": `))
		}))
		defer srv.Close()

		cli := &Client{
			BaseURL:                srv.URL,
			ExecPath:               "/usr/local/bin/seegit",
			Getenv:                 emptyEnv,
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		if _, err := cli.Check(ctx, "0.1.0"); err == nil {
			t.Fatal("expected JSON decode error")
		}
	})

	t.Run("appimage asset selection", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.4.0",
				"assets": []map[string]string{
					{
						"name":                 "seegit_0.4.0_linux_amd64.tar.gz",
						"browser_download_url": "https://example.com/seegit.tar.gz",
					},
					{
						"name":                 "seegit_0.4.0_linux_x86_64.AppImage",
						"browser_download_url": "https://example.com/seegit_0.4.0_linux_x86_64.AppImage",
					},
					{
						"name":                 "checksums.txt",
						"browser_download_url": "https://example.com/checksums.txt",
					},
				},
			})
		}))
		defer srv.Close()

		cli := &Client{
			BaseURL: srv.URL,
			GOOS:    "linux",
			GOARCH:  "amd64",
			Getenv: func(k string) string {
				if k == "APPIMAGE" {
					return "/home/alice/seegit.AppImage"
				}
				return ""
			},
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		info, err := cli.Check(ctx, "0.1.0")
		if err != nil {
			t.Fatalf("Check error: %v", err)
		}
		if info.InstallMethod != InstallAppImage || !info.SelfUpdatable {
			t.Errorf("unexpected method=%q selfUpdatable=%v", info.InstallMethod, info.SelfUpdatable)
		}
		if info.AssetName != "seegit_0.4.0_linux_x86_64.AppImage" {
			t.Errorf("AssetName = %q, want seegit_0.4.0_linux_x86_64.AppImage", info.AssetName)
		}
	})

	t.Run("appimage arm64 aarch64 asset selection", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.4.0",
				"assets": []map[string]string{
					{
						"name":                 "seegit_v0.4.0_linux_aarch64.AppImage",
						"browser_download_url": "https://example.com/seegit_v0.4.0_linux_aarch64.AppImage",
					},
				},
			})
		}))
		defer srv.Close()

		cli := &Client{
			BaseURL: srv.URL,
			GOOS:    "linux",
			GOARCH:  "arm64",
			Getenv: func(k string) string {
				if k == "APPIMAGE" {
					return "/home/alice/seegit.AppImage"
				}
				return ""
			},
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		info, err := cli.Check(ctx, "0.1.0")
		if err != nil {
			t.Fatalf("Check error: %v", err)
		}
		if info.AssetName != "seegit_v0.4.0_linux_aarch64.AppImage" {
			t.Errorf("AssetName = %q, want seegit_v0.4.0_linux_aarch64.AppImage", info.AssetName)
		}
	})

	t.Run("invalid repo rejected", func(t *testing.T) {
		cli := &Client{Repo: "../evil"}
		if _, err := cli.Check(ctx, "0.1.0"); err == nil {
			t.Fatal("expected error for invalid Repo")
		}
	})

	t.Run("windows zip selection", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.4.0",
				"assets": []map[string]string{
					{
						"name":                 "seegit_0.4.0_linux_amd64.tar.gz",
						"browser_download_url": "https://example.com/seegit.tar.gz",
					},
					{
						"name":                 "seegit_0.4.0_windows_amd64.zip",
						"browser_download_url": "https://example.com/seegit_0.4.0_windows_amd64.zip",
					},
					{
						"name":                 "checksums.txt",
						"browser_download_url": "https://example.com/checksums.txt",
					},
				},
			})
		}))
		defer srv.Close()

		cli := &Client{
			BaseURL:                srv.URL,
			GOOS:                   "windows",
			GOARCH:                 "amd64",
			ExecPath:               `C:\Program Files\seegit\seegit.exe`,
			Getenv:                 emptyEnv,
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		info, err := cli.Check(ctx, "0.1.0")
		if err != nil {
			t.Fatalf("Check error: %v", err)
		}
		if info.AssetName != "seegit_0.4.0_windows_amd64.zip" {
			t.Errorf("AssetName = %q, want seegit_0.4.0_windows_amd64.zip", info.AssetName)
		}
	})

	t.Run("managed install upgrade hints", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.5.0"})
		}))
		defer srv.Close()

		cases := []struct {
			execPath string
			look     func(string) (string, error)
			probe    probeFunc
			method   InstallMethod
			wantHint string
		}{
			{
				execPath: "/opt/homebrew/Cellar/seegit/0.1.0/bin/seegit",
				look:     noBins,
				method:   InstallHomebrew,
				wantHint: "brew upgrade seegit",
			},
			{
				execPath: "/usr/bin/seegit",
				look:     func(b string) (string, error) { return "/usr/bin/" + b, nil },
				probe:    func(_ context.Context, b string, _ ...string) bool { return b == "/usr/bin/dpkg" },
				method:   InstallDeb,
				wantHint: "sudo apt update && sudo apt install --only-upgrade seegit",
			},
			{
				execPath: "/usr/bin/seegit",
				look:     func(b string) (string, error) { return "/usr/bin/" + b, nil },
				probe:    func(_ context.Context, b string, _ ...string) bool { return b == "/usr/bin/rpm" },
				method:   InstallRPM,
				wantHint: "sudo dnf upgrade seegit",
			},
			{
				execPath: `C:\Users\alice\scoop\apps\seegit\current\seegit.exe`,
				look:     noBins,
				method:   InstallScoop,
				wantHint: "scoop update seegit",
			},
			{
				execPath: `C:\Users\alice\AppData\Local\Microsoft\WinGet\Packages\SeeHy.seegit\seegit.exe`,
				look:     noBins,
				method:   InstallWinget,
				wantHint: "winget upgrade SeeHy.seegit",
			},
		}

		for _, tc := range cases {
			cli := &Client{
				BaseURL:                srv.URL,
				ExecPath:               tc.execPath,
				Getenv:                 emptyEnv,
				LookPath:               tc.look,
				probeFn:                tc.probe,
				HTTPClient:             srv.Client(),
				AllowInsecureLocalhost: true,
			}
			info, err := cli.Check(ctx, "0.1.0")
			if err != nil {
				t.Fatalf("Check(%q) error: %v", tc.execPath, err)
			}
			if info.InstallMethod != tc.method || info.SelfUpdatable || info.UpgradeHint != tc.wantHint {
				t.Errorf("Check(%q) = (%q, self=%v, hint=%q), want (%q, false, %q)",
					tc.execPath, info.InstallMethod, info.SelfUpdatable, info.UpgradeHint, tc.method, tc.wantHint)
			}
		}
	})

	t.Run("insecure url rejection", func(t *testing.T) {
		badURLs := []struct {
			name       string
			baseURL    string
			allowLocal bool
		}{
			{name: "remote http", baseURL: "http://api.github.com", allowLocal: true},
			{name: "localhost without flag", baseURL: "http://127.0.0.1:8080", allowLocal: false},
			{name: "ipv6 loopback without flag", baseURL: "http://[::1]:8080", allowLocal: false},
			{name: "fake localhost domain", baseURL: "http://localhost.evil.example", allowLocal: true},
			{name: "file scheme", baseURL: "file:///tmp/release.json", allowLocal: true},
		}
		for _, tc := range badURLs {
			t.Run(tc.name, func(t *testing.T) {
				cli := &Client{
					BaseURL:                tc.baseURL,
					AllowInsecureLocalhost: tc.allowLocal,
				}
				_, err := cli.Check(ctx, "0.1.0")
				if !errors.Is(err, ErrInsecureURL) {
					t.Errorf("Check(%q) err = %v, want ErrInsecureURL", tc.baseURL, err)
				}
			})
		}
	})

	t.Run("cross-scheme HTTPS to HTTP redirect refused", func(t *testing.T) {
		httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"tag_name":"v9.9.9"}`))
		}))
		defer httpTarget.Close()

		tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, httpTarget.URL+r.URL.Path, http.StatusFound)
		}))
		defer tlsSrv.Close()

		cli := &Client{
			BaseURL:                tlsSrv.URL,
			ExecPath:               "/usr/local/bin/seegit",
			Getenv:                 emptyEnv,
			LookPath:               noBins,
			HTTPClient:             tlsSrv.Client(),
			AllowInsecureLocalhost: true,
		}
		_, err := cli.Check(ctx, "0.1.0")
		if !errors.Is(err, ErrInsecureURL) {
			t.Fatalf("err = %v, want ErrInsecureURL on HTTPS->HTTP redirect", err)
		}
	})
}

func TestApplyEndToEndAndSecurity(t *testing.T) {
	ctx := context.Background()
	emptyEnv := func(string) string { return "" }
	noBins := func(string) (string, error) { return "", os.ErrNotExist }

	t.Run("tar.gz check and apply with symlink resolution", func(t *testing.T) {
		dir := t.TempDir()
		realBin := filepath.Join(dir, "seegit-real")
		if err := os.WriteFile(realBin, []byte("old-binary"), 0o755); err != nil {
			t.Fatal(err)
		}
		linkBin := filepath.Join(dir, "seegit")
		if err := os.Symlink(realBin, linkBin); err != nil {
			t.Fatal(err)
		}

		newPayload := []byte("#!/bin/sh\necho seegit-v0.2.0\n")
		archiveBytes := buildTarGz(t, []archiveEntry{
			{name: "seegit_0.2.0_linux_amd64/README.md", data: []byte("readme")},
			{name: "seegit_0.2.0_linux_amd64/seegit", data: newPayload, mode: 0o755},
		})
		sum := sha256Hex(archiveBytes)
		checksums := fmt.Sprintf("%s  seegit_0.2.0_linux_amd64.tar.gz\n", sum)

		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/SeeHy-Labs/seegit/releases/latest":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"tag_name": "v0.2.0",
					"html_url": "https://github.com/SeeHy-Labs/seegit/releases/tag/v0.2.0",
					"assets": []map[string]string{
						{"name": "seegit_0.2.0_linux_amd64.tar.gz", "browser_download_url": srv.URL + "/dl/seegit_0.2.0_linux_amd64.tar.gz"},
						{"name": "checksums.txt", "browser_download_url": srv.URL + "/dl/checksums.txt"},
					},
				})
			case "/dl/checksums.txt":
				_, _ = w.Write([]byte(checksums))
			case "/dl/seegit_0.2.0_linux_amd64.tar.gz":
				_, _ = w.Write(archiveBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		cli := &Client{
			BaseURL:                srv.URL,
			GOOS:                   "linux",
			GOARCH:                 "amd64",
			ExecPath:               linkBin,
			Getenv:                 emptyEnv,
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}

		info, err := cli.Check(ctx, "0.1.0")
		if err != nil {
			t.Fatalf("Check error: %v", err)
		}
		if err := cli.Apply(ctx, info); err != nil {
			t.Fatalf("Apply error: %v", err)
		}

		got, err := os.ReadFile(realBin)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, newPayload) {
			t.Fatalf("updated binary = %q, want %q", got, newPayload)
		}
		st, err := os.Stat(realBin)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0 {
			t.Errorf("updated binary permissions %v are not executable", st.Mode().Perm())
		}
		if _, err := os.Stat(realBin + ".old"); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %s.old to be removed, stat err = %v", realBin, err)
		}
	})

	t.Run("zip windows binary replacement", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "seegit.exe")
		if err := os.WriteFile(target, []byte("old-win-exe"), 0o755); err != nil {
			t.Fatal(err)
		}

		newPayload := []byte("MZ-new-windows-binary")
		zipBytes := buildZip(t, []archiveEntry{
			{name: "README.md", data: []byte("docs")},
			{name: "seegit_0.2.0_windows_amd64/seegit.exe", data: newPayload},
		})
		checksums := fmt.Sprintf("%s  seegit_0.2.0_windows_amd64.zip\n", sha256Hex(zipBytes))

		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/dl/checksums.txt":
				_, _ = w.Write([]byte(checksums))
			case "/dl/seegit.zip":
				_, _ = w.Write(zipBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		cli := &Client{
			GOOS:                   "windows",
			GOARCH:                 "amd64",
			ExecPath:               target,
			Getenv:                 emptyEnv,
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		info := &ReleaseInfo{
			AssetName:     "seegit_0.2.0_windows_amd64.zip",
			AssetURL:      srv.URL + "/dl/seegit.zip",
			ChecksumURL:   srv.URL + "/dl/checksums.txt",
			InstallMethod: InstallStandalone,
			SelfUpdatable: true,
		}
		if err := cli.Apply(ctx, info); err != nil {
			t.Fatalf("Apply error: %v", err)
		}
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, newPayload) {
			t.Fatalf("updated binary = %q, want %q", got, newPayload)
		}
	})

	t.Run("appimage direct binary replacement", func(t *testing.T) {
		dir := t.TempDir()
		appImagePath := filepath.Join(dir, "seegit.AppImage")
		if err := os.WriteFile(appImagePath, []byte("old-appimage"), 0o755); err != nil {
			t.Fatal(err)
		}

		newAppImage := []byte("ELF-AppImage-v0.2.0")
		checksums := fmt.Sprintf("%s *./seegit_0.2.0_linux_x86_64.AppImage\n", sha256Hex(newAppImage))

		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/dl/checksums.txt":
				_, _ = w.Write([]byte(checksums))
			case "/dl/seegit.AppImage":
				_, _ = w.Write(newAppImage)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		cli := &Client{
			GOOS:   "linux",
			GOARCH: "amd64",
			Getenv: func(k string) string {
				if k == "APPIMAGE" {
					return appImagePath
				}
				return ""
			},
			LookPath:               noBins,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		info := &ReleaseInfo{
			AssetName:     "seegit_0.2.0_linux_x86_64.AppImage",
			AssetURL:      srv.URL + "/dl/seegit.AppImage",
			ChecksumURL:   srv.URL + "/dl/checksums.txt",
			InstallMethod: InstallAppImage,
			SelfUpdatable: true,
		}
		if err := cli.Apply(ctx, info); err != nil {
			t.Fatalf("Apply error: %v", err)
		}
		got, err := os.ReadFile(appImagePath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, newAppImage) {
			t.Fatalf("updated AppImage = %q, want %q", got, newAppImage)
		}
	})

	t.Run("tampered asset returns ErrChecksumMismatch and leaves original untouched", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "seegit")
		orig := []byte("original-safe-binary")
		if err := os.WriteFile(target, orig, 0o755); err != nil {
			t.Fatal(err)
		}

		tampered := buildTarGz(t, []archiveEntry{{name: "seegit", data: []byte("evil-binary")}})
		validOther := buildTarGz(t, []archiveEntry{{name: "seegit", data: []byte("good-binary")}})
		checksums := fmt.Sprintf("%s  seegit_0.2.0_linux_amd64.tar.gz\n", sha256Hex(validOther))

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/checksums.txt" {
				_, _ = w.Write([]byte(checksums))
				return
			}
			_, _ = w.Write(tampered)
		}))
		defer srv.Close()

		cli := &Client{
			ExecPath:               target,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		err := cli.Apply(ctx, &ReleaseInfo{
			AssetName:     "seegit_0.2.0_linux_amd64.tar.gz",
			AssetURL:      srv.URL + "/asset.tar.gz",
			ChecksumURL:   srv.URL + "/checksums.txt",
			InstallMethod: InstallStandalone,
			SelfUpdatable: true,
		})
		if !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
		got, _ := os.ReadFile(target)
		if !bytes.Equal(got, orig) {
			t.Fatalf("original binary modified: got %q, want %q", got, orig)
		}
	})

	t.Run("missing checksum entry returns ErrChecksumNotFound", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "seegit")
		orig := []byte("original")
		if err := os.WriteFile(target, orig, 0o755); err != nil {
			t.Fatal(err)
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  other.tar.gz\n"))
		}))
		defer srv.Close()

		cli := &Client{
			ExecPath:               target,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		err := cli.Apply(ctx, &ReleaseInfo{
			AssetName:     "seegit_0.2.0_linux_amd64.tar.gz",
			AssetURL:      srv.URL + "/asset.tar.gz",
			ChecksumURL:   srv.URL + "/checksums.txt",
			InstallMethod: InstallStandalone,
			SelfUpdatable: true,
		})
		if !errors.Is(err, ErrChecksumNotFound) {
			t.Fatalf("err = %v, want ErrChecksumNotFound", err)
		}
		got, _ := os.ReadFile(target)
		if !bytes.Equal(got, orig) {
			t.Fatalf("original binary modified")
		}
	})

	t.Run("managed install returns ErrManagedInstall", func(t *testing.T) {
		cli := &Client{}
		err := cli.Apply(ctx, &ReleaseInfo{
			InstallMethod: InstallHomebrew,
			SelfUpdatable: false,
		})
		if !errors.Is(err, ErrManagedInstall) {
			t.Fatalf("err = %v, want ErrManagedInstall", err)
		}
	})

	t.Run("nil info and missing URLs", func(t *testing.T) {
		cli := &Client{}
		if err := cli.Apply(ctx, nil); err == nil {
			t.Fatal("expected error for nil ReleaseInfo")
		}
		if err := cli.Apply(ctx, &ReleaseInfo{SelfUpdatable: true}); !errors.Is(err, ErrAssetNotFound) {
			t.Fatalf("err = %v, want ErrAssetNotFound", err)
		}
		if err := cli.Apply(ctx, &ReleaseInfo{
			SelfUpdatable: true,
			AssetName:     "seegit_0.2.0_linux_amd64.tar.gz",
			AssetURL:      "https://example.com/a.tar.gz",
		}); !errors.Is(err, ErrChecksumNotFound) {
			t.Fatalf("err = %v, want ErrChecksumNotFound", err)
		}
	})

	t.Run("insecure HTTP URL rejected in Apply", func(t *testing.T) {
		cli := &Client{AllowInsecureLocalhost: false}
		err := cli.Apply(ctx, &ReleaseInfo{
			AssetName:     "seegit_0.2.0_linux_amd64.tar.gz",
			AssetURL:      "http://127.0.0.1:9999/asset.tar.gz",
			ChecksumURL:   "https://example.com/checksums.txt",
			InstallMethod: InstallStandalone,
			SelfUpdatable: true,
		})
		if !errors.Is(err, ErrInsecureURL) {
			t.Fatalf("err = %v, want ErrInsecureURL", err)
		}

		err = cli.Apply(ctx, &ReleaseInfo{
			AssetName:     "seegit_0.2.0_linux_amd64.tar.gz",
			AssetURL:      "https://example.com/asset.tar.gz",
			ChecksumURL:   "http://example.com/checksums.txt",
			InstallMethod: InstallStandalone,
			SelfUpdatable: true,
		})
		if !errors.Is(err, ErrInsecureURL) {
			t.Fatalf("err = %v, want ErrInsecureURL for insecure ChecksumURL", err)
		}
	})

	t.Run("cross-scheme redirect rejected during Apply", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "seegit")
		if err := os.WriteFile(target, []byte("orig"), 0o755); err != nil {
			t.Fatal(err)
		}

		httpAsset := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("should-never-reach"))
		}))
		defer httpAsset.Close()

		var tlsSrv *httptest.Server
		tlsSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/checksums.txt" {
				_, _ = w.Write([]byte("0000000000000000000000000000000000000000000000000000000000000000  seegit_0.2.0_linux_amd64.tar.gz\n"))
				return
			}
			http.Redirect(w, r, httpAsset.URL+"/asset.tar.gz", http.StatusFound)
		}))
		defer tlsSrv.Close()

		cli := &Client{
			ExecPath:               target,
			HTTPClient:             tlsSrv.Client(),
			AllowInsecureLocalhost: true,
		}
		err := cli.Apply(ctx, &ReleaseInfo{
			AssetName:     "seegit_0.2.0_linux_amd64.tar.gz",
			AssetURL:      tlsSrv.URL + "/asset.tar.gz",
			ChecksumURL:   tlsSrv.URL + "/checksums.txt",
			InstallMethod: InstallStandalone,
			SelfUpdatable: true,
		})
		if !errors.Is(err, ErrInsecureURL) {
			t.Fatalf("err = %v, want ErrInsecureURL", err)
		}
	})

	t.Run("archive path traversal rejected in tar.gz and zip", func(t *testing.T) {
		traversalPayloads := []struct {
			name    string
			isZip   bool
			entries []archiveEntry
		}{
			{
				name:    "tar dotdot",
				entries: []archiveEntry{{name: "../seegit", data: []byte("evil")}},
			},
			{
				name: "tar good then dotdot",
				entries: []archiveEntry{
					{name: "seegit", data: []byte("ok")},
					{name: "sub/../../evil", data: []byte("evil")},
				},
			},
			{
				name:    "tar absolute",
				entries: []archiveEntry{{name: "/usr/local/bin/seegit", data: []byte("evil")}},
			},
			{
				name:    "tar backslash traversal",
				entries: []archiveEntry{{name: `..\..\seegit`, data: []byte("evil")}},
			},
			{
				name:    "zip dotdot",
				isZip:   true,
				entries: []archiveEntry{{name: "../seegit.exe", data: []byte("evil")}},
			},
			{
				name:    "zip absolute",
				isZip:   true,
				entries: []archiveEntry{{name: "/seegit.exe", data: []byte("evil")}},
			},
			{
				name:    "zip windows drive",
				isZip:   true,
				entries: []archiveEntry{{name: `C:\seegit.exe`, data: []byte("evil")}},
			},
		}

		for _, tc := range traversalPayloads {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				target := filepath.Join(dir, "seegit")
				orig := []byte("safe-orig")
				if err := os.WriteFile(target, orig, 0o755); err != nil {
					t.Fatal(err)
				}

				var archiveBytes []byte
				assetName := "seegit_0.2.0_linux_amd64.tar.gz"
				if tc.isZip {
					assetName = "seegit_0.2.0_windows_amd64.zip"
					archiveBytes = buildZip(t, tc.entries)
				} else {
					archiveBytes = buildTarGz(t, tc.entries)
				}
				checksums := fmt.Sprintf("%s  %s\n", sha256Hex(archiveBytes), assetName)

				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/checksums.txt" {
						_, _ = w.Write([]byte(checksums))
						return
					}
					_, _ = w.Write(archiveBytes)
				}))
				defer srv.Close()

				cli := &Client{
					ExecPath:               target,
					HTTPClient:             srv.Client(),
					AllowInsecureLocalhost: true,
				}
				err := cli.Apply(ctx, &ReleaseInfo{
					AssetName:     assetName,
					AssetURL:      srv.URL + "/asset",
					ChecksumURL:   srv.URL + "/checksums.txt",
					InstallMethod: InstallStandalone,
					SelfUpdatable: true,
				})
				if err == nil {
					t.Fatalf("expected error for path traversal archive %q", tc.name)
				}
				got, _ := os.ReadFile(target)
				if !bytes.Equal(got, orig) {
					t.Fatalf("original binary modified after traversal error")
				}
			})
		}
	})

	t.Run("missing binary in archive returns ErrAssetNotFound", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "seegit")
		if err := os.WriteFile(target, []byte("orig"), 0o755); err != nil {
			t.Fatal(err)
		}

		archiveBytes := buildTarGz(t, []archiveEntry{{name: "README.md", data: []byte("only docs")}})
		checksums := fmt.Sprintf("%s  seegit_0.2.0_linux_amd64.tar.gz\n", sha256Hex(archiveBytes))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/checksums.txt" {
				_, _ = w.Write([]byte(checksums))
				return
			}
			_, _ = w.Write(archiveBytes)
		}))
		defer srv.Close()

		cli := &Client{
			ExecPath:               target,
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		err := cli.Apply(ctx, &ReleaseInfo{
			AssetName:     "seegit_0.2.0_linux_amd64.tar.gz",
			AssetURL:      srv.URL + "/asset",
			ChecksumURL:   srv.URL + "/checksums.txt",
			InstallMethod: InstallStandalone,
			SelfUpdatable: true,
		})
		if !errors.Is(err, ErrAssetNotFound) {
			t.Fatalf("err = %v, want ErrAssetNotFound", err)
		}
	})

	t.Run("atomicReplaceBinary rollback restores original on rename failure", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "seegit")
		orig := []byte("original-intact")
		if err := os.WriteFile(target, orig, 0o755); err != nil {
			t.Fatal(err)
		}

		missingStaged := filepath.Join(dir, "does-not-exist")
		if err := atomicReplaceBinary(missingStaged, target); err == nil {
			t.Fatal("expected error when staged file does not exist")
		}
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("original binary lost after rollback: %v", err)
		}
		if !bytes.Equal(got, orig) {
			t.Fatalf("rolled back binary = %q, want %q", got, orig)
		}
		if _, err := os.Stat(target + ".old"); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected .old to be restored back to target, stat err = %v", err)
		}
	})

	t.Run("CleanupOldBinary removes stale backup and ignores missing", func(t *testing.T) {
		dir := t.TempDir()
		binPath := filepath.Join(dir, "seegit")
		if err := os.WriteFile(binPath, []byte("current"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := CleanupOldBinary(binPath); err != nil {
			t.Fatalf("CleanupOldBinary with no .old returned error: %v", err)
		}

		oldPath := binPath + ".old"
		if err := os.WriteFile(oldPath, []byte("stale"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := CleanupOldBinary(binPath); err != nil {
			t.Fatalf("CleanupOldBinary returned error: %v", err)
		}
		if _, err := os.Stat(oldPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %s to be deleted, stat err = %v", oldPath, err)
		}

		// Also test symlink target cleanup.
		realBin := filepath.Join(dir, "seegit-target")
		if err := os.WriteFile(realBin, []byte("current"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(realBin+".old", []byte("stale"), 0o755); err != nil {
			t.Fatal(err)
		}
		linkBin := filepath.Join(dir, "seegit-link")
		if err := os.Symlink(realBin, linkBin); err != nil {
			t.Fatal(err)
		}
		if err := CleanupOldBinary(linkBin); err != nil {
			t.Fatalf("CleanupOldBinary(symlink) returned error: %v", err)
		}
		if _, err := os.Stat(realBin + ".old"); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("expected %s.old to be deleted", realBin)
		}
	})

	t.Run("private repo Check and Apply send token only to same-origin API", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "custombin")
		if err := os.WriteFile(target, []byte("v1"), 0o755); err != nil {
			t.Fatal(err)
		}

		newPayload := []byte("v2-private")
		archiveBytes := buildTarGz(t, []archiveEntry{{name: "custombin", data: newPayload}})
		checksums := fmt.Sprintf("# comment\n\ninvalid line\n%s  custombin_0.2.0_linux_arm64.tar.gz\n", sha256Hex(archiveBytes))

		var assetAccept, assetAuth string
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/Acme/tools/releases/latest":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"tag_name": "v0.2.0",
					"assets": []map[string]string{
						{
							"name":                 "custombin_0.2.0_linux_arm64.tar.gz",
							"url":                  srv.URL + "/assets/1",
							"browser_download_url": "https://github.com/Acme/tools/releases/download/v0.2.0/custombin_0.2.0_linux_arm64.tar.gz",
						},
						{
							"name":                 "checksums.txt",
							"url":                  srv.URL + "/assets/2",
							"browser_download_url": "https://github.com/Acme/tools/releases/download/v0.2.0/checksums.txt",
						},
					},
				})
			case "/assets/2":
				_, _ = w.Write([]byte(checksums))
			case "/assets/1":
				assetAccept = r.Header.Get("Accept")
				assetAuth = r.Header.Get("Authorization")
				_, _ = w.Write(archiveBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		cli := &Client{
			BaseURL:                srv.URL,
			Repo:                   "Acme/tools",
			BinName:                "custombin",
			GOOS:                   "linux",
			GOARCH:                 "arm64",
			ExecPath:               target,
			Getenv:                 emptyEnv,
			LookPath:               noBins,
			TokenFn:                func(context.Context, string) string { return "synthetic-private-tok" },
			HTTPClient:             srv.Client(),
			AllowInsecureLocalhost: true,
		}
		info, err := cli.Check(ctx, "0.1.0")
		if err != nil {
			t.Fatalf("Check error: %v", err)
		}
		if err := cli.Apply(ctx, info); err != nil {
			t.Fatalf("Apply error: %v", err)
		}
		if assetAccept != "application/octet-stream" {
			t.Errorf("asset Accept = %q, want application/octet-stream", assetAccept)
		}
		if assetAuth != "Bearer synthetic-private-tok" {
			t.Errorf("asset Authorization = %q, want Bearer synthetic-private-tok", assetAuth)
		}
		got, _ := os.ReadFile(target)
		if !bytes.Equal(got, newPayload) {
			t.Fatalf("updated binary = %q, want %q", got, newPayload)
		}
	})

	t.Run("runPackageProbe handles missing binary cleanly", func(t *testing.T) {
		if runPackageProbe(ctx, "/nonexistent/package/manager/probe") {
			t.Fatal("expected false for missing probe binary")
		}
	})
}

type archiveEntry struct {
	name string
	data []byte
	mode int64
}

func buildTarGz(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		if err := tw.WriteHeader(&tar.Header{
			Name: e.name,
			Mode: mode,
			Size: int64(len(e.data)),
		}); err != nil {
			t.Fatalf("tar WriteHeader(%q): %v", e.name, err)
		}
		if _, err := tw.Write(e.data); err != nil {
			t.Fatalf("tar Write(%q): %v", e.name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

func buildZip(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatalf("zip Create(%q): %v", e.name, err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatalf("zip Write(%q): %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip Close: %v", err)
	}
	return buf.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
