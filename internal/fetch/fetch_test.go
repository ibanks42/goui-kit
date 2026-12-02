package fetch

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func buildTarZst(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(zw)
	for name, data := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(data)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestEnsureTarZstAndCache(t *testing.T) {
	arc := buildTarZst(t, map[string][]byte{
		"goui-kit-0.2.1-linux-x86_64/VERSIONS":                               []byte("version: 0.2.1\n"),
		"goui-kit-0.2.1-linux-x86_64/THIRD_PARTY.md":                         []byte("# Third-Party Notices\n"),
		"goui-kit-0.2.1-linux-x86_64/licences/THIRD_PARTY.md":                []byte("# Third-Party Notices\n"),
		"goui-kit-0.2.1-linux-x86_64/licences/texts/anyhow-1.0.104/LICENSE":  []byte("MIT license text\n"),
		"goui-kit-0.2.1-linux-x86_64/lib/libgouikit.so":                      []byte("ship-so"),
		"goui-kit-0.2.1-linux-x86_64/lib/diag/libgouikit.so":                 []byte("diag-so"),
		"goui-kit-0.2.1-linux-x86_64/lib/libgouikit_static.a":                []byte("static-a"),
		"goui-kit-0.2.1-linux-x86_64/docs/README.md":                         []byte("ignored"),
	})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/v0.2.1/SHA256SUMS":
			fmt.Fprintf(w, "%s  goui-kit-0.2.1-linux-x86_64.tar.zst\n", shaHex(arc))
		case "/v0.2.1/goui-kit-0.2.1-linux-x86_64.tar.zst":
			_, _ = w.Write(arc)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cacheRoot := t.TempDir()
	t.Setenv("GK_CACHE_DIR", cacheRoot)

	// Concurrent callers share one verified download via lockfile.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	dirs := make(chan string, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := Ensure(Options{
				Version:  "0.2.1",
				Platform: "linux-x86_64",
				BaseURL:  srv.URL,
				Quiet:    true,
			})
			errs <- err
			dirs <- d
		}()
	}
	wg.Wait()
	close(errs)
	close(dirs)
	for err := range errs {
		if err != nil {
			t.Fatalf("Ensure failed: %v", err)
		}
	}
	libDir := <-dirs
	if got, ok := CachedLibDir("0.2.1", "linux-x86_64"); !ok || got != libDir {
		t.Fatalf("CachedLibDir = (%q, %v), want (%q, true)", got, ok, libDir)
	}
	if b, err := os.ReadFile(filepath.Join(libDir, "diag", "libgouikit.so")); err != nil || string(b) != "diag-so" {
		t.Fatalf("diag lib = (%q, %v)", b, err)
	}
	cacheDir := filepath.Dir(libDir)
	if b, err := os.ReadFile(filepath.Join(cacheDir, "THIRD_PARTY.md")); err != nil || string(b) != "# Third-Party Notices\n" {
		t.Fatalf("THIRD_PARTY.md = (%q, %v)", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(cacheDir, "licences", "THIRD_PARTY.md")); err != nil || string(b) != "# Third-Party Notices\n" {
		t.Fatalf("licences/THIRD_PARTY.md = (%q, %v)", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(cacheDir, "licences", "texts", "anyhow-1.0.104", "LICENSE")); err != nil || string(b) != "MIT license text\n" {
		t.Fatalf("licences/texts/anyhow-1.0.104/LICENSE = (%q, %v)", b, err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "docs", "README.md")); err == nil {
		t.Fatal("docs/README.md should not be extracted into binary cache")
	}

	// Second call hits cache with zero HTTP requests.
	before := hits.Load()
	if _, err := Ensure(Options{Version: "0.2.1", Platform: "linux-x86_64", BaseURL: srv.URL, Quiet: true}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != before {
		t.Fatalf("expected cache hit with 0 HTTP requests, got %d new hits", hits.Load()-before)
	}
}

func TestEnsureZipAndBadHash(t *testing.T) {
	arc := buildZip(t, map[string][]byte{
		"goui-kit-0.2.1-windows-x86_64/VERSIONS":                              []byte("version: 0.2.1\n"),
		"goui-kit-0.2.1-windows-x86_64/THIRD_PARTY.md":                        []byte("# Notices\n"),
		"goui-kit-0.2.1-windows-x86_64/licences/texts/foo-1.0.0/LICENSE-APACHE": []byte("Apache-2.0\n"),
		"goui-kit-0.2.1-windows-x86_64/lib/gouikit.dll":                       []byte("ship-dll"),
		"goui-kit-0.2.1-windows-x86_64/lib/diag/gouikit.dll":                  []byte("diag-dll"),
	})
	bad := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0.2.1/SHA256SUMS":
			h := shaHex(arc)
			if bad {
				h = "0000000000000000000000000000000000000000000000000000000000000000"
			}
			fmt.Fprintf(w, "%s  goui-kit-0.2.1-windows-x86_64.zip\n", h)
		case "/v0.2.1/goui-kit-0.2.1-windows-x86_64.zip":
			_, _ = w.Write(arc)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("GK_CACHE_DIR", t.TempDir())
	bad = true
	if _, err := Ensure(Options{Version: "0.2.1", Platform: "windows-x86_64", BaseURL: srv.URL, Quiet: true}); err == nil {
		t.Fatal("expected SHA-256 mismatch error")
	}
	if _, ok := CachedLibDir("0.2.1", "windows-x86_64"); ok {
		t.Fatal("failed download should not mark cache complete")
	}

	bad = false
	libDir, err := Ensure(Options{Version: "0.2.1", Platform: "windows-x86_64", BaseURL: srv.URL, Quiet: true})
	if err != nil {
		t.Fatalf("zip Ensure failed: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(libDir, "gouikit.dll")); err != nil || string(b) != "ship-dll" {
		t.Fatalf("gouikit.dll = (%q, %v)", b, err)
	}
	cacheDir := filepath.Dir(libDir)
	if b, err := os.ReadFile(filepath.Join(cacheDir, "THIRD_PARTY.md")); err != nil || string(b) != "# Notices\n" {
		t.Fatalf("THIRD_PARTY.md = (%q, %v)", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(cacheDir, "licences", "texts", "foo-1.0.0", "LICENSE-APACHE")); err != nil || string(b) != "Apache-2.0\n" {
		t.Fatalf("licences/texts/foo-1.0.0/LICENSE-APACHE = (%q, %v)", b, err)
	}
}

func TestWantMember(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"goui-kit-0.2.1-linux-x86_64/VERSIONS", "VERSIONS", true},
		{"goui-kit-0.2.1-linux-x86_64/THIRD_PARTY.md", "THIRD_PARTY.md", true},
		{"goui-kit-0.2.1-linux-x86_64/lib", "lib", true},
		{"goui-kit-0.2.1-linux-x86_64/lib/libgouikit.so", "lib/libgouikit.so", true},
		{"goui-kit-0.2.1-linux-x86_64/lib/diag/libgouikit.so", "lib/diag/libgouikit.so", true},
		{"goui-kit-0.2.1-linux-x86_64/licences", "licences", true},
		{"goui-kit-0.2.1-linux-x86_64/licences/THIRD_PARTY.md", "licences/THIRD_PARTY.md", true},
		{"goui-kit-0.2.1-linux-x86_64/licences/texts/crate-1.0.0/LICENSE", "licences/texts/crate-1.0.0/LICENSE", true},
		{"goui-kit-0.2.1-windows-x86_64\\licences\\texts\\crate-1.0.0\\LICENSE", "licences/texts/crate-1.0.0/LICENSE", true},
		{"goui-kit-0.2.1-linux-x86_64/docs/README.md", "", false},
		{"goui-kit-0.2.1-linux-x86_64/licences/../evil", "", false},
		{"goui-kit-0.2.1-linux-x86_64/licences/../../evil", "", false},
		{"THIRD_PARTY.md", "", false},
	}
	for _, tc := range cases {
		got, ok := wantMember(tc.raw)
		if ok != tc.ok || got != tc.want {
			t.Errorf("wantMember(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestVersionedCacheIsolation(t *testing.T) {
	t.Setenv("GK_CACHE_DIR", t.TempDir())
	oldDir, err := CacheDir("0.2.0", "linux-x86_64")
	if err != nil {
		t.Fatal(err)
	}
	newDir, err := CacheDir("0.2.1", "linux-x86_64")
	if err != nil {
		t.Fatal(err)
	}
	if oldDir == newDir {
		t.Fatalf("expected distinct versioned cache dirs, both were %q", oldDir)
	}
	if err := os.MkdirAll(filepath.Join(oldDir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, ".complete"), []byte("deadbeef\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := CachedLibDir("0.2.0", "linux-x86_64"); !ok {
		t.Fatal("expected 0.2.0 cache to register as complete")
	}
	if _, ok := CachedLibDir("0.2.1", "linux-x86_64"); ok {
		t.Fatal("0.2.0 cache must not satisfy 0.2.1")
	}
}
