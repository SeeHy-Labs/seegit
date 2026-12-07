package updater

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type probeFunc func(ctx context.Context, bin string, args ...string) bool

// InstallMethod returns the detected installation method for the configured executable.
func (c *Client) InstallMethod() InstallMethod {
	execPath := strings.TrimSpace(c.ExecPath)
	if execPath == "" {
		if exe, err := os.Executable(); err == nil {
			execPath = exe
		}
	}
	return detectInstallMethodWithProbe(execPath, c.Getenv, c.LookPath, c.probeFn)
}

// DetectInstallMethod classifies how execPath was installed based on environment
// variables, path conventions, and system package ownership probes.
func DetectInstallMethod(execPath string, getenv func(string) string, lookPath func(string) (string, error)) InstallMethod {
	return detectInstallMethodWithProbe(execPath, getenv, lookPath, nil)
}

func detectInstallMethodWithProbe(
	execPath string,
	getenv func(string) string,
	lookPath func(string) (string, error),
	probe probeFunc,
) InstallMethod {
	if getenv == nil {
		getenv = os.Getenv
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if probe == nil {
		probe = runPackageProbe
	}

	if strings.TrimSpace(getenv("APPIMAGE")) != "" {
		return InstallAppImage
	}

	candidates := pathCandidates(execPath)
	for _, p := range candidates {
		norm := normalizeSlashLower(p)
		switch {
		case strings.Contains(norm, "/cellar/") || strings.Contains(norm, "/homebrew/") || strings.Contains(norm, "/linuxbrew/"):
			return InstallHomebrew
		case strings.Contains(norm, "/scoop/apps/"):
			return InstallScoop
		case strings.Contains(norm, "/winget/packages/"):
			return InstallWinget
		}
	}

	for _, p := range candidates {
		norm := normalizeSlashLower(p)
		if !strings.HasPrefix(norm, "/usr/bin/") {
			continue
		}
		if dpkgPath, err := lookPath("dpkg"); err == nil && strings.TrimSpace(dpkgPath) != "" {
			if probe(context.Background(), dpkgPath, "-S", p) {
				return InstallDeb
			}
		}
		if rpmPath, err := lookPath("rpm"); err == nil && strings.TrimSpace(rpmPath) != "" {
			if probe(context.Background(), rpmPath, "-qf", p) {
				return InstallRPM
			}
		}
		if apkPath, err := lookPath("apk"); err == nil && strings.TrimSpace(apkPath) != "" {
			if probe(context.Background(), apkPath, "info", "--who-owns", p) {
				return InstallAPK
			}
		}
	}

	return InstallStandalone
}

func pathCandidates(execPath string) []string {
	trimmed := strings.TrimSpace(execPath)
	if trimmed == "" {
		return nil
	}
	candidates := []string{trimmed}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil && resolved != "" && resolved != trimmed {
		candidates = append(candidates, resolved)
	}
	return candidates
}

func normalizeSlashLower(p string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"))
}

func runPackageProbe(ctx context.Context, bin string, args ...string) bool {
	if strings.TrimSpace(bin) == "" {
		return false
	}
	tctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, bin, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run() == nil
}

func isSelfUpdatable(method InstallMethod) bool {
	return method == InstallStandalone || method == InstallAppImage
}

func upgradeHint(method InstallMethod, bin string) string {
	switch method {
	case InstallHomebrew:
		return "brew upgrade " + bin
	case InstallDeb:
		return fmt.Sprintf("sudo apt update && sudo apt install --only-upgrade %s", bin)
	case InstallRPM:
		return "sudo dnf upgrade " + bin
	case InstallAPK:
		return "sudo apk upgrade " + bin
	case InstallScoop:
		return "scoop update " + bin
	case InstallWinget:
		return "winget upgrade SeeHy." + bin
	default:
		return ""
	}
}
