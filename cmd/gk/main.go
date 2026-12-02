// Command gk builds, runs, tests, and caches native libraries for Go apps using goui-kit.
//
// Install once per Go module with Go 1.24+:
//
//	go get -tool github.com/ibanks42/goui-kit/cmd/gk
//
// Then:
//
//	go tool gk build -o bin/myapp .   # single-file stripped static binary (auto-fetches lib)
//	go tool gk run .                  # fast dynamic purego run
//	go tool gk test ./...             # headless tests using cached lib/diag/
//	go tool gk fetch                  # pre-warm cache (optional; build/run/test auto-fetch)
//	go tool gk env                    # print cached library paths
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ibanks42/goui-kit/internal/fetch"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "build":
		err = cmdBuild(os.Args[2:])
	case "run":
		err = cmdRun(os.Args[2:])
	case "test":
		err = cmdTest(os.Args[2:])
	case "fetch":
		err = cmdFetch(os.Args[2:])
	case "env":
		err = cmdEnv(os.Args[2:])
	case "version", "-v", "--version":
		fmt.Printf("goui-kit v%s\n", fetch.Version)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "gk: unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			os.Exit(ee.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "gk: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `gk - goui-kit Go build and native library helper (v%s)

Usage:
  gk build [--shared] [--no-strip] [--lib DIR] [go build args...]
      Build a single-file static binary with symbol & OS dead-stripping.
      Auto-fetches the matching goui-kit native library into the user cache.
      Pass --shared (or --dynamic) for a fast CGO_ENABLED=0 purego build.

  gk run [go run args...]
      Run a Go app in fast dynamic purego mode (auto-fetches library if needed).

  gk test [go test args...]
      Run Go tests in dynamic mode so gk.RunHeadless auto-uses cached lib/diag/.

  gk fetch [--platform PLAT] [--dir DIR] [--force] [--version VER]
      Download and SHA-256 verify the prebuilt native library into the cache.

  gk env [--platform PLAT] [--version VER]
      Print goui-kit version, platform, and cache paths.

  gk version
      Print the goui-kit version.
`, fetch.Version)
}

type buildOpts struct {
	shared  bool
	noStrip bool
	libDir  string
	version string
	goArgs  []string
}

func parseBuildArgs(args []string) (buildOpts, error) {
	var o buildOpts
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.goArgs = append(o.goArgs, args[i:]...)
			break
		}
		switch {
		case a == "--shared" || a == "-shared" || a == "--dynamic" || a == "-dynamic":
			o.shared = true
		case a == "--no-strip" || a == "-no-strip":
			o.noStrip = true
		case a == "--lib" || a == "-lib":
			if i+1 >= len(args) {
				return o, fmt.Errorf("%s requires a directory path", a)
			}
			i++
			o.libDir = args[i]
		case strings.HasPrefix(a, "--lib="):
			o.libDir = strings.TrimPrefix(a, "--lib=")
		case strings.HasPrefix(a, "-lib="):
			o.libDir = strings.TrimPrefix(a, "-lib=")
		case a == "--version":
			if i+1 >= len(args) {
				return o, fmt.Errorf("--version requires a version string")
			}
			i++
			o.version = args[i]
		case strings.HasPrefix(a, "--version="):
			o.version = strings.TrimPrefix(a, "--version=")
		default:
			o.goArgs = append(o.goArgs, a)
		}
	}
	return o, nil
}

func targetOS() string {
	if v := os.Getenv("GOOS"); v != "" {
		return v
	}
	return runtime.GOOS
}

func targetArch() string {
	if v := os.Getenv("GOARCH"); v != "" {
		return v
	}
	return runtime.GOARCH
}

// staticLDFlags returns the -ldflags fragment for symbol stripping and dead-stripping
// unused GPUI-kit component families on targetGOOS.
func staticLDFlags(targetGOOS string, hasLLD bool) string {
	switch targetGOOS {
	case "darwin":
		return "-s -w -extldflags=-Wl,-dead_strip,-dead_strip_dylibs"
	case "windows":
		if hasLLD {
			return "-s -w '-extldflags=-fuse-ld=lld -Wl,--gc-sections,--icf=safe,-Xlink=-force:multipleres'"
		}
		return "-s -w -extldflags=-Wl,--gc-sections"
	default:
		return "-s -w -extldflags=-Wl,--gc-sections"
	}
}

// mergeFlag merges extra into an existing -name / -name=... flag in args, or prepends it.
func mergeFlag(args []string, name, extra, sep string) []string {
	if extra == "" {
		return args
	}
	out := make([]string, 0, len(args)+2)
	merged := false
	dash1 := "-" + name
	dash2 := "--" + name
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if !merged {
				out = append(out, dash1+"="+extra)
				merged = true
			}
			out = append(out, args[i:]...)
			return out
		}
		if !merged && (a == dash1 || a == dash2) && i+1 < len(args) {
			out = append(out, dash1, args[i+1]+sep+extra)
			i++
			merged = true
			continue
		}
		if !merged && strings.HasPrefix(a, dash1+"=") {
			out = append(out, a+sep+extra)
			merged = true
			continue
		}
		if !merged && strings.HasPrefix(a, dash2+"=") {
			out = append(out, dash1+"="+strings.TrimPrefix(a, dash2+"=")+sep+extra)
			merged = true
			continue
		}
		out = append(out, a)
	}
	if !merged {
		out = append([]string{dash1 + "=" + extra}, out...)
	}
	return out
}

func resolveStaticLibDir(explicit, ver, goos, goarch string) (string, error) {
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		return abs, nil
	}
	if env := strings.TrimSpace(os.Getenv("GK_LIB")); env != "" {
		st, err := os.Stat(env)
		if err == nil && st.IsDir() {
			if _, aerr := os.Stat(filepath.Join(env, "libgouikit_static.a")); aerr == nil {
				return filepath.Abs(env)
			}
		}
	}
	plat, _, err := fetch.Platform(goos, goarch)
	if err != nil {
		return "", err
	}
	return fetch.Ensure(fetch.Options{Version: ver, Platform: plat})
}

func cmdBuild(args []string) error {
	opts, err := parseBuildArgs(args)
	if err != nil {
		return err
	}
	goos := targetOS()
	goarch := targetArch()
	goArgs := append([]string(nil), opts.goArgs...)
	env := os.Environ()

	if opts.shared {
		env = setEnv(env, "CGO_ENABLED", "0")
		if !opts.noStrip {
			goArgs = mergeFlag(goArgs, "ldflags", "-s -w", " ")
		}
		return runGo(env, append([]string{"build"}, goArgs...)...)
	}

	libDir, err := resolveStaticLibDir(opts.libDir, opts.version, goos, goarch)
	if err != nil {
		return err
	}
	staticLib := filepath.Join(libDir, "libgouikit_static.a")
	if _, err := os.Stat(staticLib); err != nil {
		return fmt.Errorf("static library not found at %s", staticLib)
	}

	cgoLD := "-L" + filepath.ToSlash(libDir)
	if prev := strings.TrimSpace(os.Getenv("CGO_LDFLAGS")); prev != "" {
		cgoLD = cgoLD + " " + prev
	}
	env = setEnv(env, "CGO_ENABLED", "1")
	env = setEnv(env, "CGO_LDFLAGS", cgoLD)

	goArgs = mergeFlag(goArgs, "tags", "gkstatic", ",")
	if !opts.noStrip {
		_, lldErr := exec.LookPath("ld.lld")
		goArgs = mergeFlag(goArgs, "ldflags", staticLDFlags(goos, lldErr == nil), " ")
	}
	return runGo(env, append([]string{"build"}, goArgs...)...)
}

func ensureDynamicCache() error {
	if os.Getenv("GK_LIB") != "" || os.Getenv("GK_NO_DOWNLOAD") != "" {
		return nil
	}
	_, err := fetch.Ensure(fetch.Options{})
	return err
}

func cmdRun(args []string) error {
	if err := ensureDynamicCache(); err != nil {
		return err
	}
	env := setEnv(os.Environ(), "CGO_ENABLED", "0")
	return runGo(env, append([]string{"run"}, args...)...)
}

func cmdTest(args []string) error {
	if err := ensureDynamicCache(); err != nil {
		return err
	}
	env := setEnv(os.Environ(), "CGO_ENABLED", "0")
	return runGo(env, append([]string{"test"}, args...)...)
}

func cmdFetch(args []string) error {
	fs := flag.NewFlagSet("gk fetch", flag.ContinueOnError)
	ver := fs.String("version", fetch.Version, "goui-kit release version")
	plat := fs.String("platform", "", "target platform (linux-x86_64, macos-universal, windows-x86_64)")
	dir := fs.String("dir", "", "destination directory (defaults to user cache dir)")
	force := fs.Bool("force", false, "re-download even if already cached")
	if err := fs.Parse(args); err != nil {
		return err
	}
	libDir, err := fetch.Ensure(fetch.Options{
		Version:  *ver,
		Platform: *plat,
		DestDir:  *dir,
		Force:    *force,
	})
	if err != nil {
		return err
	}
	fmt.Println(libDir)
	return nil
}

func cmdEnv(args []string) error {
	return writeEnv(os.Stdout, args)
}

func writeEnv(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("gk env", flag.ContinueOnError)
	ver := fs.String("version", fetch.Version, "goui-kit release version")
	plat := fs.String("platform", "", "target platform")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p := *plat
	if p == "" {
		var err error
		p, _, err = fetch.Platform(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return err
		}
	}
	cacheDir, err := fetch.CacheDir(*ver, p)
	if err != nil {
		return err
	}
	libDir := filepath.Join(cacheDir, "lib")
	_, cached := fetch.CachedLibDir(*ver, p)
	fmt.Fprintf(w, "GK_VERSION=%s\n", strings.TrimPrefix(*ver, "v"))
	fmt.Fprintf(w, "GK_PLATFORM=%s\n", p)
	fmt.Fprintf(w, "GK_CACHE_DIR=%s\n", cacheDir)
	fmt.Fprintf(w, "GK_LIB=%s\n", libDir)
	fmt.Fprintf(w, "GK_DIAG_LIB=%s\n", filepath.Join(libDir, "diag"))
	fmt.Fprintf(w, "GK_THIRD_PARTY=%s\n", filepath.Join(cacheDir, "THIRD_PARTY.md"))
	fmt.Fprintf(w, "GK_LICENCES=%s\n", filepath.Join(cacheDir, "licences"))
	fmt.Fprintf(w, "GK_CACHED=%v\n", cached)
	return nil
}

func setEnv(env []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			if !replaced {
				out = append(out, prefix+val)
				replaced = true
			}
			continue
		}
		out = append(out, e)
	}
	if !replaced {
		out = append(out, prefix+val)
	}
	return out
}

func runGo(env []string, args ...string) error {
	cmd := exec.Command("go", args...)
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
