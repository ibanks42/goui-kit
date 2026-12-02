package main

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMergeFlag(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		flag  string
		extra string
		sep   string
		want  []string
	}{
		{
			name:  "prepend when absent",
			args:  []string{"-o", "bin/app", "."},
			flag:  "tags",
			extra: "gkstatic",
			sep:   ",",
			want:  []string{"-tags=gkstatic", "-o", "bin/app", "."},
		},
		{
			name:  "merge equals form",
			args:  []string{"-tags=foo", "-o", "bin/app", "."},
			flag:  "tags",
			extra: "gkstatic",
			sep:   ",",
			want:  []string{"-tags=foo,gkstatic", "-o", "bin/app", "."},
		},
		{
			name:  "merge separate arg form",
			args:  []string{"-ldflags", "-X main.ver=1", "."},
			flag:  "ldflags",
			extra: "-s -w",
			sep:   " ",
			want:  []string{"-ldflags", "-X main.ver=1 -s -w", "."},
		},
		{
			name:  "stop before double dash",
			args:  []string{"--", "-tags=other"},
			flag:  "tags",
			extra: "gkstatic",
			sep:   ",",
			want:  []string{"-tags=gkstatic", "--", "-tags=other"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mergeFlag(tc.args, tc.flag, tc.extra, tc.sep)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("mergeFlag = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestStaticLDFlags(t *testing.T) {
	if got := staticLDFlags("linux", false); got != "-s -w -extldflags=-Wl,--gc-sections" {
		t.Fatalf("linux = %q", got)
	}
	if got := staticLDFlags("darwin", false); got != "-s -w -extldflags=-Wl,-dead_strip,-dead_strip_dylibs" {
		t.Fatalf("darwin = %q", got)
	}
	if got := staticLDFlags("windows", true); got != "-s -w '-extldflags=-fuse-ld=lld -Wl,--gc-sections,--icf=safe,-Xlink=-force:multipleres'" {
		t.Fatalf("windows lld = %q", got)
	}
	if got := staticLDFlags("windows", false); got != "-s -w -extldflags=-Wl,--gc-sections" {
		t.Fatalf("windows gnu = %q", got)
	}
}

func TestParseBuildArgs(t *testing.T) {
	o, err := parseBuildArgs([]string{"--shared", "--no-strip", "--lib", "/tmp/lib", "-o", "bin/app", "./cmd/app"})
	if err != nil {
		t.Fatal(err)
	}
	if !o.shared || !o.noStrip || o.libDir != "/tmp/lib" {
		t.Fatalf("unexpected opts: %+v", o)
	}
	want := []string{"-o", "bin/app", "./cmd/app"}
	if !reflect.DeepEqual(o.goArgs, want) {
		t.Fatalf("goArgs = %#v, want %#v", o.goArgs, want)
	}
}

func TestWriteEnv(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GK_CACHE_DIR", root)
	var buf bytes.Buffer
	if err := writeEnv(&buf, []string{"-version", "0.2.1", "-platform", "linux-x86_64"}); err != nil {
		t.Fatalf("writeEnv failed: %v", err)
	}
	wantDir := filepath.Join(root, "v0.2.1-linux-x86_64")
	got := buf.String()
	for _, line := range []string{
		"GK_VERSION=0.2.1",
		"GK_PLATFORM=linux-x86_64",
		"GK_CACHE_DIR=" + wantDir,
		"GK_LIB=" + filepath.Join(wantDir, "lib"),
		"GK_DIAG_LIB=" + filepath.Join(wantDir, "lib", "diag"),
		"GK_THIRD_PARTY=" + filepath.Join(wantDir, "THIRD_PARTY.md"),
		"GK_LICENCES=" + filepath.Join(wantDir, "licences"),
		"GK_CACHED=false",
	} {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("writeEnv output missing %q:\n%s", line, got)
		}
	}
}
