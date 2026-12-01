package main

import (
	"reflect"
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
	if got := staticLDFlags("darwin", false); got != "-s -w -extldflags=-Wl,-dead_strip" {
		t.Fatalf("darwin = %q", got)
	}
	if got := staticLDFlags("windows", true); got != "-s -w '-extldflags=-fuse-ld=lld -Wl,--gc-sections,-Xlink=-force:multipleres'" {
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
