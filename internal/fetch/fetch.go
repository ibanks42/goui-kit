// Package fetch downloads, SHA-256 verifies, and caches prebuilt goui-kit
// native library archives from GitHub Releases into the user cache directory.
package fetch

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

// DefaultBaseURL is the GitHub Releases base URL for goui-kit archives.
const DefaultBaseURL = "https://github.com/ibanks42/goui-kit/releases/download"

// Options controls where and how a goui-kit native library archive is fetched.
type Options struct {
	Version  string // semver without leading "v" (defaults to fetch.Version)
	Platform string // e.g. "linux-x86_64", "macos-universal", "windows-x86_64" (defaults to host)
	BaseURL  string // defaults to GK_RELEASE_BASE_URL or DefaultBaseURL
	DestDir  string // target directory holding lib/, licences/, THIRD_PARTY.md, and VERSIONS (defaults to user cache dir)
	Force    bool   // re-download even if .complete exists
	Quiet    bool   // suppress stderr progress lines
}

// Platform maps a Go GOOS/GOARCH pair to the goui-kit release platform name and archive extension.
func Platform(goos, goarch string) (platform, ext string, err error) {
	switch goos {
	case "linux":
		if goarch == "amd64" {
			return "linux-x86_64", "tar.zst", nil
		}
	case "darwin":
		if goarch == "arm64" || goarch == "amd64" {
			return "macos-universal", "tar.zst", nil
		}
	case "windows":
		if goarch == "amd64" {
			return "windows-x86_64", "zip", nil
		}
	}
	return "", "", fmt.Errorf("no prebuilt goui-kit library for %s/%s (supported: linux/amd64, darwin/arm64, darwin/amd64, windows/amd64)", goos, goarch)
}

// ArchiveExt returns the release archive extension ("zip" or "tar.zst") for platform.
func ArchiveExt(platform string) (string, error) {
	switch platform {
	case "linux-x86_64", "macos-universal":
		return "tar.zst", nil
	case "windows-x86_64":
		return "zip", nil
	default:
		return "", fmt.Errorf("unknown goui-kit platform %q (expected linux-x86_64, macos-universal, or windows-x86_64)", platform)
	}
}

// CacheRoot returns the base cache directory for goui-kit native libraries.
func CacheRoot() (string, error) {
	if v := strings.TrimSpace(os.Getenv("GK_CACHE_DIR")); v != "" {
		return v, nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("cannot locate user cache directory (set GK_CACHE_DIR to override): %w", err)
	}
	return filepath.Join(base, "goui-kit"), nil
}

// CacheDir returns the versioned cache directory for (version, platform).
func CacheDir(version, platform string) (string, error) {
	if version == "" {
		version = Version
	}
	version = strings.TrimPrefix(version, "v")
	if platform == "" {
		var err error
		platform, _, err = Platform(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return "", err
		}
	}
	root, err := CacheRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "v"+version+"-"+platform), nil
}

// CachedLibDir returns the cached lib/ directory if a verified extraction already exists.
func CachedLibDir(version, platform string) (string, bool) {
	dir, err := CacheDir(version, platform)
	if err != nil {
		return "", false
	}
	if !isComplete(dir) {
		return "", false
	}
	libDir := filepath.Join(dir, "lib")
	st, err := os.Stat(libDir)
	if err != nil || !st.IsDir() {
		return "", false
	}
	return libDir, true
}

func isComplete(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".complete"))
	return err == nil
}

// Ensure guarantees that lib/ for opts.Version and opts.Platform is present and
// SHA-256 verified in opts.DestDir (or the default user cache), downloading and
// extracting it atomically on first use. Returns the path to the lib/ directory.
func Ensure(opts Options) (string, error) {
	ver := strings.TrimPrefix(opts.Version, "v")
	if ver == "" {
		ver = Version
	}
	plat := opts.Platform
	var ext string
	var err error
	if plat == "" {
		plat, ext, err = Platform(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return "", err
		}
	} else {
		ext, err = ArchiveExt(plat)
		if err != nil {
			return "", err
		}
	}
	dest := opts.DestDir
	if dest == "" {
		dest, err = CacheDir(ver, plat)
		if err != nil {
			return "", err
		}
	}
	if !opts.Force && isComplete(dest) {
		return filepath.Join(dest, "lib"), nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", fmt.Errorf("creating cache directory: %w", err)
	}

	lockPath := dest + ".lock"
	unlock, waited, err := acquireLock(lockPath, dest, opts.Force)
	if err != nil {
		return "", err
	}
	defer unlock()
	if waited && !opts.Force && isComplete(dest) {
		return filepath.Join(dest, "lib"), nil
	}
	if !opts.Force && isComplete(dest) {
		return filepath.Join(dest, "lib"), nil
	}

	baseURL := strings.TrimRight(opts.BaseURL, "/")
	if baseURL == "" {
		if env := strings.TrimRight(os.Getenv("GK_RELEASE_BASE_URL"), "/"); env != "" {
			baseURL = env
		} else {
			baseURL = DefaultBaseURL
		}
	}

	archiveName := fmt.Sprintf("goui-kit-%s-%s.%s", ver, plat, ext)
	tagURL := fmt.Sprintf("%s/v%s", baseURL, ver)
	sumsURL := tagURL + "/SHA256SUMS"
	arcURL := tagURL + "/" + archiveName

	if !opts.Quiet {
		fmt.Fprintf(os.Stderr, "goui-kit: downloading v%s for %s...\n", ver, plat)
	}

	client := &http.Client{Timeout: 10 * time.Minute}
	wantHash, err := fetchExpectedSHA256(client, sumsURL, archiveName)
	if err != nil {
		return "", err
	}

	dlFile := fmt.Sprintf("%s.dl.%d", dest, os.Getpid())
	defer os.Remove(dlFile)
	gotHash, err := downloadAndHash(client, arcURL, dlFile)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(gotHash, wantHash) {
		return "", fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", archiveName, wantHash, gotHash)
	}

	stage := fmt.Sprintf("%s.tmp.%d", dest, os.Getpid())
	os.RemoveAll(stage)
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)

	if ext == "zip" {
		err = extractZip(dlFile, stage)
	} else {
		err = extractTarZst(dlFile, stage)
	}
	if err != nil {
		return "", fmt.Errorf("extracting %s: %w", archiveName, err)
	}
	if st, err := os.Stat(filepath.Join(stage, "lib")); err != nil || !st.IsDir() {
		return "", fmt.Errorf("archive %s did not contain a lib/ directory", archiveName)
	}
	if err := os.WriteFile(filepath.Join(stage, ".complete"), []byte(wantHash+"\n"), 0o644); err != nil {
		return "", err
	}
	if opts.Force {
		_ = os.RemoveAll(dest)
	}
	if err := os.Rename(stage, dest); err != nil {
		// Another process might have raced on non-Force; accept if complete.
		if isComplete(dest) {
			return filepath.Join(dest, "lib"), nil
		}
		return "", fmt.Errorf("committing cached library to %s: %w", dest, err)
	}
	if !opts.Quiet {
		fmt.Fprintf(os.Stderr, "goui-kit: cached v%s in %s\n", ver, dest)
	}
	return filepath.Join(dest, "lib"), nil
}

func acquireLock(lockPath, dest string, force bool) (func(), bool, error) {
	deadline := time.Now().Add(10 * time.Minute)
	waited := false
	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(lockPath) }, waited, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, false, fmt.Errorf("creating lock %s: %w", lockPath, err)
		}
		if !force && isComplete(dest) {
			return func() {}, true, nil
		}
		// Reclaim abandoned locks older than 15 minutes.
		if st, serr := os.Stat(lockPath); serr == nil && time.Since(st.ModTime()) > 15*time.Minute {
			_ = os.Remove(lockPath)
			continue
		}
		if time.Now().After(deadline) {
			return nil, false, fmt.Errorf("timed out waiting for lock %s (remove it if no other goui-kit process is downloading)", lockPath)
		}
		waited = true
		time.Sleep(200 * time.Millisecond)
	}
}

func fetchExpectedSHA256(client *http.Client, url, filename string) (string, error) {
	resp, err := client.Get(url)
	if err != nil {
		return "", fmt.Errorf("fetching %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetching %s: HTTP %s", url, resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 {
			name := strings.TrimPrefix(fields[1], "*")
			if name == filename {
				return fields[0], nil
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("reading %s: %w", url, err)
	}
	return "", fmt.Errorf("%s not listed in %s", filename, url)
}

func downloadAndHash(client *http.Client, url, dst string) (string, error) {
	resp, err := client.Get(url)
	if err != nil {
		return "", fmt.Errorf("downloading %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("downloading %s: HTTP %s", url, resp.Status)
	}
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), resp.Body)
	closeErr := f.Close()
	if err != nil {
		return "", fmt.Errorf("downloading %s: %w", url, err)
	}
	if closeErr != nil {
		return "", closeErr
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// wantMember filters archive entries to lib/**, licences/**, THIRD_PARTY.md,
// and VERSIONS, returning the relative target path inside stage (with the
// top-level archive folder stripped).
func wantMember(raw string) (string, bool) {
	clean := path.Clean(strings.ReplaceAll(raw, "\\", "/"))
	clean = strings.TrimPrefix(clean, "./")
	clean = strings.TrimPrefix(clean, "/")
	i := strings.IndexByte(clean, '/')
	if i < 0 {
		return "", false
	}
	rel := clean[i+1:]
	if rel == "" || strings.HasPrefix(rel, "..") || strings.Contains(rel, "/../") {
		return "", false
	}
	if rel == "VERSIONS" || rel == "THIRD_PARTY.md" ||
		rel == "lib" || strings.HasPrefix(rel, "lib/") ||
		rel == "licences" || strings.HasPrefix(rel, "licences/") {
		return rel, true
	}
	return "", false
}

func writeExtractedFile(dst string, mode os.FileMode, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if mode == 0 {
		mode = 0o644
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode&0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func extractTarZst(archivePath, stage string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := zstd.NewReader(f)
	if err != nil {
		return err
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, ok := wantMember(hdr.Name)
		if !ok {
			continue
		}
		dst := filepath.Join(stage, filepath.FromSlash(rel))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := writeExtractedFile(dst, os.FileMode(hdr.Mode), tr); err != nil {
				return err
			}
		}
	}
}

func extractZip(archivePath, stage string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, zf := range zr.File {
		rel, ok := wantMember(zf.Name)
		if !ok {
			continue
		}
		dst := filepath.Join(stage, filepath.FromSlash(rel))
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		err = writeExtractedFile(dst, zf.Mode(), rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
