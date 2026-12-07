package updater

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/security"
)

// Apply downloads, SHA-256 verifies, extracts, and atomically replaces the
// target binary using the release information from Check.
func (c *Client) Apply(ctx context.Context, info *ReleaseInfo) error {
	if info == nil {
		return errors.New("release info must not be nil")
	}
	if !info.SelfUpdatable || (info.InstallMethod != "" && !isSelfUpdatable(info.InstallMethod)) {
		return ErrManagedInstall
	}
	if strings.TrimSpace(info.AssetName) == "" || strings.TrimSpace(info.AssetURL) == "" {
		return ErrAssetNotFound
	}
	if strings.TrimSpace(info.ChecksumURL) == "" {
		return ErrChecksumNotFound
	}
	if err := validateURL(info.AssetURL, c.AllowInsecureLocalhost); err != nil {
		return err
	}
	if err := validateURL(info.ChecksumURL, c.AllowInsecureLocalhost); err != nil {
		return err
	}

	baseURL := c.baseURL()
	token := c.resolveToken(ctx, baseURL)
	client := c.effectiveHTTPClient()

	checksumsData, err := c.fetchChecksums(ctx, client, info.ChecksumURL, token, baseURL)
	if err != nil {
		return err
	}
	expectedSum, err := lookupChecksum(checksumsData, info.AssetName)
	if err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "seegit-update-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	_ = os.Chmod(tmpDir, 0o700)

	assetPath := filepath.Join(tmpDir, "asset.download")
	actualSum, err := c.downloadToFile(ctx, client, info.AssetURL, token, baseURL, assetPath)
	if err != nil {
		return err
	}
	if !hmac.Equal(actualSum, expectedSum) {
		return fmt.Errorf("%w: got %x, want %x", ErrChecksumMismatch, actualSum, expectedSum)
	}

	targetPath, err := resolveTargetPath(c.ExecPath, info.InstallMethod, c.Getenv)
	if err != nil {
		return err
	}

	stagedPath, err := stageBinary(assetPath, info.AssetName, c.binName(), info.InstallMethod, filepath.Dir(targetPath))
	if err != nil {
		return err
	}
	cleanupStaged := true
	defer func() {
		if cleanupStaged {
			_ = os.Remove(stagedPath)
		}
	}()

	if err := atomicReplaceBinary(stagedPath, targetPath); err != nil {
		return err
	}
	cleanupStaged = false
	return nil
}

// CleanupOldBinary removes any leftover "<execPath>.old" backup file created
// during an earlier update (for example when Windows locked a running binary).
func CleanupOldBinary(execPath string) error {
	target := strings.TrimSpace(execPath)
	if target == "" {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable path: %w", err)
		}
		target = exe
	}

	var firstErr error
	for _, p := range pathCandidates(target) {
		if err := os.Remove(p + ".old"); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (c *Client) fetchChecksums(ctx context.Context, client *http.Client, checksumURL, token, baseURL string) ([]byte, error) {
	req, err := newDownloadRequest(ctx, checksumURL, token, baseURL)
	if err != nil {
		return nil, fmt.Errorf("download checksums: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, wrapHTTPError("download checksums", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, statusError("download checksums", resp.StatusCode, resp.Body)
	}
	data, err := readBounded(resp.Body, maxChecksumsBytes)
	if err != nil {
		return nil, fmt.Errorf("download checksums: %w", err)
	}
	return data, nil
}

func (c *Client) downloadToFile(ctx context.Context, client *http.Client, assetURL, token, baseURL, dstPath string) ([]byte, error) {
	req, err := newDownloadRequest(ctx, assetURL, token, baseURL)
	if err != nil {
		return nil, fmt.Errorf("download asset: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, wrapHTTPError("download asset", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, statusError("download asset", resp.StatusCode, resp.Body)
	}

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create temp download file: %w", err)
	}
	defer f.Close()

	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxAssetBytes+1)
	n, err := io.Copy(f, io.TeeReader(limited, hasher))
	if err != nil {
		return nil, fmt.Errorf("download asset: %w", err)
	}
	if n > maxAssetBytes {
		return nil, fmt.Errorf("download asset: response exceeded maximum allowed size (%d bytes)", maxAssetBytes)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("close temp download file: %w", err)
	}
	return hasher.Sum(nil), nil
}

func newDownloadRequest(ctx context.Context, targetURL, token, baseURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %s", security.RedactSecrets(err.Error()))
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	if token != "" && sameOriginHost(targetURL, baseURL) {
		req.Header.Set("Accept", "application/octet-stream")
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, nil
}

func lookupChecksum(data []byte, assetName string) ([]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		sep := strings.IndexAny(line, " \t")
		if sep <= 0 {
			continue
		}
		hashHex := line[:sep]
		if len(hashHex) != 64 {
			continue
		}
		digest, err := hex.DecodeString(hashHex)
		if err != nil || len(digest) != sha256.Size {
			continue
		}

		filePart := strings.TrimLeft(line[sep:], " \t")
		filePart = strings.TrimPrefix(filePart, "*")
		filePart = strings.TrimPrefix(filePart, "./")
		if filePart == assetName {
			return digest, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("parse checksums: %w", err)
	}
	return nil, fmt.Errorf("%w: %s", ErrChecksumNotFound, assetName)
}

func resolveTargetPath(execPath string, method InstallMethod, getenv func(string) string) (string, error) {
	target := strings.TrimSpace(execPath)
	if target == "" && method == InstallAppImage {
		if getenv == nil {
			getenv = os.Getenv
		}
		if appImage := strings.TrimSpace(getenv("APPIMAGE")); appImage != "" {
			target = appImage
		}
	}
	if target == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("resolve executable path: %w", err)
		}
		target = exe
	}
	if resolved, err := filepath.EvalSymlinks(target); err == nil && resolved != "" {
		target = resolved
	}
	return target, nil
}

func stageBinary(assetPath, assetName, bin string, method InstallMethod, targetDir string) (string, error) {
	lower := strings.ToLower(assetName)
	switch {
	case method == InstallAppImage || strings.HasSuffix(lower, ".appimage"):
		return copyVerifiedAppImage(assetPath, targetDir)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return extractFromTarGz(assetPath, bin, targetDir)
	case strings.HasSuffix(lower, ".zip"):
		return extractFromZip(assetPath, bin, targetDir)
	default:
		return "", fmt.Errorf("%w: unsupported archive format %q", ErrAssetNotFound, assetName)
	}
}

func copyVerifiedAppImage(assetPath, targetDir string) (string, error) {
	src, err := os.Open(assetPath)
	if err != nil {
		return "", fmt.Errorf("open downloaded AppImage: %w", err)
	}
	defer src.Close()

	staged, stagedPath, err := createStagedFile(targetDir)
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = staged.Close()
			_ = os.Remove(stagedPath)
		}
	}()

	if err := copyBounded(staged, src, maxAssetBytes); err != nil {
		return "", fmt.Errorf("stage AppImage: %w", err)
	}
	if err := finalizeStagedFile(staged, stagedPath); err != nil {
		return "", err
	}
	cleanup = false
	return stagedPath, nil
}

func extractFromTarGz(archivePath, bin, targetDir string) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("open gzip stream: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(io.LimitReader(gz, maxTarStreamBytes))

	var stagedPath string
	var found bool
	var foundRoot bool
	cleanupOnErr := func() {
		if stagedPath != "" {
			_ = os.Remove(stagedPath)
		}
	}

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cleanupOnErr()
			return "", fmt.Errorf("read tar entry: %w", err)
		}

		clean, base, err := validateArchivePath(hdr.Name)
		if err != nil {
			cleanupOnErr()
			return "", err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if !matchesBinaryName(base, bin) {
			continue
		}
		if hdr.Size < 0 || hdr.Size > maxAssetBytes {
			cleanupOnErr()
			return "", fmt.Errorf("archive binary %q exceeds maximum allowed size (%d bytes)", clean, maxAssetBytes)
		}

		isRoot := clean == base
		// Keep the first root-level match; only replace a nested match with a root match.
		if foundRoot || (found && !isRoot) {
			continue
		}
		if found {
			_ = os.Remove(stagedPath)
			stagedPath = ""
		}

		staged, p, err := createStagedFile(targetDir)
		if err != nil {
			cleanupOnErr()
			return "", err
		}
		if err := copyBounded(staged, tr, maxAssetBytes); err != nil {
			_ = staged.Close()
			_ = os.Remove(p)
			cleanupOnErr()
			return "", fmt.Errorf("extract %q: %w", clean, err)
		}
		if err := finalizeStagedFile(staged, p); err != nil {
			_ = os.Remove(p)
			cleanupOnErr()
			return "", err
		}
		stagedPath = p
		found = true
		foundRoot = isRoot
	}

	if !found {
		return "", fmt.Errorf("%w: binary %q not found in archive", ErrAssetNotFound, bin)
	}
	return stagedPath, nil
}

func extractFromZip(archivePath, bin, targetDir string) (string, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", fmt.Errorf("open zip archive: %w", err)
	}
	defer zr.Close()

	var match *zip.File
	var matchClean string
	for _, zf := range zr.File {
		clean, base, err := validateArchivePath(zf.Name)
		if err != nil {
			return "", err
		}
		if zf.FileInfo().IsDir() || zf.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if !matchesBinaryName(base, bin) {
			continue
		}
		if match == nil || (clean == base && matchClean != path.Base(matchClean)) {
			match = zf
			matchClean = clean
		}
	}

	if match == nil {
		return "", fmt.Errorf("%w: binary %q not found in archive", ErrAssetNotFound, bin)
	}
	if match.UncompressedSize64 > uint64(maxAssetBytes) {
		return "", fmt.Errorf("archive binary %q exceeds maximum allowed size (%d bytes)", matchClean, maxAssetBytes)
	}

	rc, err := match.Open()
	if err != nil {
		return "", fmt.Errorf("open zip entry %q: %w", matchClean, err)
	}
	defer rc.Close()

	staged, stagedPath, err := createStagedFile(targetDir)
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = staged.Close()
			_ = os.Remove(stagedPath)
		}
	}()

	if err := copyBounded(staged, rc, maxAssetBytes); err != nil {
		return "", fmt.Errorf("extract %q: %w", matchClean, err)
	}
	if err := finalizeStagedFile(staged, stagedPath); err != nil {
		return "", err
	}
	cleanup = false
	return stagedPath, nil
}

func validateArchivePath(rawName string) (clean, base string, err error) {
	if rawName == "" || strings.ContainsRune(rawName, 0) {
		return "", "", fmt.Errorf("invalid archive entry path %q", rawName)
	}
	if strings.HasPrefix(rawName, "/") || strings.HasPrefix(rawName, "\\") || hasDrivePrefix(rawName) {
		return "", "", fmt.Errorf("archive entry %q uses absolute path", rawName)
	}

	norm := strings.ReplaceAll(rawName, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", "", fmt.Errorf("archive entry %q contains path traversal", rawName)
		}
	}

	cleaned := strings.TrimPrefix(path.Clean(norm), "./")
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", "", fmt.Errorf("invalid archive entry path %q", rawName)
	}
	return cleaned, path.Base(cleaned), nil
}

func hasDrivePrefix(p string) bool {
	if len(p) < 2 {
		return false
	}
	c := p[0]
	return ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) && p[1] == ':'
}

func matchesBinaryName(base, bin string) bool {
	return base == bin || base == bin+".exe"
}

func createStagedFile(targetDir string) (*os.File, string, error) {
	f, err := os.CreateTemp(targetDir, ".seegit-update-*")
	if err != nil {
		return nil, "", fmt.Errorf("create staged binary: %w", err)
	}
	return f, f.Name(), nil
}

func copyBounded(dst io.Writer, src io.Reader, limit int64) error {
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("size exceeded maximum allowed (%d bytes)", limit)
	}
	return nil
}

func finalizeStagedFile(f *os.File, stagedPath string) error {
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync staged binary: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close staged binary: %w", err)
	}
	if err := os.Chmod(stagedPath, 0o755); err != nil {
		return fmt.Errorf("chmod staged binary: %w", err)
	}
	return nil
}

func atomicReplaceBinary(stagedPath, targetPath string) error {
	if _, err := os.Stat(targetPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(stagedPath, targetPath); err != nil {
				return fmt.Errorf("install binary: %w", err)
			}
			return nil
		}
		return fmt.Errorf("stat target binary: %w", err)
	}

	oldPath := targetPath + ".old"
	_ = os.Remove(oldPath)

	if err := os.Rename(targetPath, oldPath); err != nil {
		return fmt.Errorf("backup existing binary: %w", err)
	}
	if err := os.Rename(stagedPath, targetPath); err != nil {
		_ = os.Rename(oldPath, targetPath)
		return fmt.Errorf("replace binary: %w", err)
	}
	// Best-effort cleanup; Windows locks running binaries moved to .old until next launch.
	_ = os.Remove(oldPath)
	return nil
}
