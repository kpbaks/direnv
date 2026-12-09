package cmd

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	prev := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = prev }()
	fn()
	_ = w.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestSplitPath(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"", []string{}},
		{"/usr/bin", []string{"/usr/bin"}},
		{"/usr/bin:/bin", []string{"/usr/bin", "/bin"}},
		{"/usr/bin:", []string{"/usr/bin", ""}},
	}
	for _, tt := range tests {
		got := splitPath(tt.in)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("splitPath(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestDiffPathDirs(t *testing.T) {
	added, removed := diffPathDirs("/usr/bin:/bin", "/proj/bin:/usr/bin")
	if !reflect.DeepEqual(added, []string{"/proj/bin"}) {
		t.Errorf("added = %v, want [/proj/bin]", added)
	}
	if !reflect.DeepEqual(removed, []string{"/bin"}) {
		t.Errorf("removed = %v, want [/bin]", removed)
	}

	added, removed = diffPathDirs("/usr/bin", "/usr/bin")
	if len(added) != 0 || len(removed) != 0 {
		t.Errorf("no-change diff = %v, %v, want empty", added, removed)
	}

	added, removed = diffPathDirs("", "/a:/b")
	if !reflect.DeepEqual(added, []string{"/a", "/b"}) || len(removed) != 0 {
		t.Errorf("empty before = %v, %v, want [/a /b], []", added, removed)
	}
}

func TestCommonPathDirs(t *testing.T) {
	got := commonPathDirs("/a:/b:/c", "/c:/a:/d")
	want := []string{"/a", "/c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("commonPathDirs = %v, want %v", got, want)
	}
}

func writeExecutable(t *testing.T, dir, name string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
}

func TestListExecutables(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "b-tool", 0o755)
	writeExecutable(t, dir, "a-tool", 0o700)
	writeExecutable(t, dir, "not-exec", 0o644)
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := listExecutables(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a-tool", "b-tool"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("listExecutables = %v, want %v", got, want)
	}
}

func TestBuildPathReport(t *testing.T) {
	root := t.TempDir()
	oldDir := filepath.Join(root, "old")
	newDir := filepath.Join(root, "new")
	for _, d := range []string{oldDir, newDir} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// foo exists in the old PATH dir, so the new foo shadows it
	writeExecutable(t, oldDir, "foo", 0o755)
	writeExecutable(t, oldDir, "old-only", 0o755)
	// new dir exposes foo (shadowing) and bar (new), plus a non-executable
	writeExecutable(t, newDir, "foo", 0o755)
	writeExecutable(t, newDir, "bar", 0o755)
	writeExecutable(t, newDir, "README", 0o644)

	before := oldDir + ":/usr/bin"
	after := newDir + ":" + oldDir + ":/usr/bin"

	report := buildPathReport("/rc/.envrc", before, after)

	if report.RC != "/rc/.envrc" {
		t.Errorf("RC = %q", report.RC)
	}
	if len(report.Added) != 1 || report.Added[0].Dir != newDir {
		t.Fatalf("Added = %+v, want one entry for %q", report.Added, newDir)
	}
	if len(report.Removed) != 0 {
		t.Errorf("Removed = %v, want empty", report.Removed)
	}

	progs := report.Added[0].Programs
	if len(progs) != 2 {
		t.Fatalf("Programs = %+v, want 2 entries", progs)
	}
	// sorted by name: bar, foo
	if progs[0].Name != "bar" || progs[0].Shadows != "" {
		t.Errorf("progs[0] = %+v, want bar without shadow", progs[0])
	}
	if progs[0].Path != filepath.Join(newDir, "bar") {
		t.Errorf("progs[0].Path = %q", progs[0].Path)
	}
	if progs[1].Name != "foo" || progs[1].Shadows != filepath.Join(oldDir, "foo") {
		t.Errorf("progs[1] = %+v, want foo shadowing %q", progs[1], filepath.Join(oldDir, "foo"))
	}
}

func TestBuildPathReportRemovedDir(t *testing.T) {
	report := buildPathReport("/rc/.envrc", "/a:/b", "/a")
	if !reflect.DeepEqual(report.Removed, []string{"/b"}) {
		t.Errorf("Removed = %v, want [/b]", report.Removed)
	}
	if len(report.Added) != 0 {
		t.Errorf("Added = %v, want empty", report.Added)
	}
}

func TestBuildPathReportNoChange(t *testing.T) {
	report := buildPathReport("/rc/.envrc", "/a:/b", "/a:/b")
	if len(report.Added) != 0 || len(report.Removed) != 0 {
		t.Errorf("report = %+v, want no changes", report)
	}
}

func TestPrintPathReportPlainColor(t *testing.T) {
	report := pathReport{
		RC: "/rc/.envrc",
		Added: []addedDir{{
			Dir: "/new",
			Programs: []programEntry{
				{Name: "foo", Path: "/new/foo", Dir: "/new", Shadows: "/old/foo"},
				{Name: "bar", Path: "/new/bar", Dir: "/new"},
			},
		}},
		Removed: []string{"/old"},
	}

	colored := captureStdout(t, func() { printPathReportPlain(report, true) })
	for _, want := range []string{ansiBold, ansiGreen, ansiYellow, ansiRed, "(shadows /old/foo)"} {
		if !strings.Contains(colored, want) {
			t.Errorf("colored output missing %q:\n%s", want, colored)
		}
	}

	plain := captureStdout(t, func() { printPathReportPlain(report, false) })
	if strings.Contains(plain, "\033[") {
		t.Errorf("plain output contains escape codes:\n%s", plain)
	}
	if !strings.Contains(plain, "+ /new") || !strings.Contains(plain, "- /old") {
		t.Errorf("plain output missing entries:\n%s", plain)
	}
}
