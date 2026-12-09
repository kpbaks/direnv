package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderEnvDiff(t *testing.T) {
	e1 := Env{
		"FOO":      "old",
		"GONE":     "bye",
		"PATH":     "/a:/b:/c",
		"MULTI":    "l1\nl2",
		"SAME":     "same",
		"DIRENV_X": "internal",
		"OLDPWD":   "/ignored",
	}
	e2 := Env{
		"FOO":      "new",
		"NEW":      "hi",
		"PATH":     "/x:/a:/b",
		"MULTI":    "l1\nl2",
		"SAME":     "same",
		"DIRENV_X": "internal2",
	}

	diff := BuildEnvDiff(e1, e2)
	got := renderEnvDiff(diff, plainDiffPalette)
	want := `~FOO
  - old
  + new
-GONE=bye
+NEW=hi
~PATH (1 added, 1 removed)
  - /c
  + /x
`
	if got != want {
		t.Errorf("renderEnvDiff mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderEnvDiffAddedAndRemovedListVar(t *testing.T) {
	e1 := Env{"PATH": "/a:/b"}
	e2 := Env{"PATH": "/a:/b", "MANPATH": "/man:/doc"}

	diff := BuildEnvDiff(e1, e2)
	got := renderEnvDiff(diff, plainDiffPalette)
	want := `+MANPATH (2 added)
  + /man
  + /doc
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	diff = BuildEnvDiff(e2, e1)
	got = renderEnvDiff(diff, plainDiffPalette)
	want = `-MANPATH (2 removed)
  - /man
  - /doc
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderEnvDiffMultiLine(t *testing.T) {
	e1 := Env{"CERT": "old1\nold2"}
	e2 := Env{"CERT": "new1"}

	got := renderEnvDiff(BuildEnvDiff(e1, e2), plainDiffPalette)
	want := `~CERT
  - old1
  - old2
  + new1
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	got = renderEnvDiff(BuildEnvDiff(Env{}, e2), plainDiffPalette)
	want = `+CERT=new1
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderEnvDiffReorderedListFallsBackToPlain(t *testing.T) {
	e1 := Env{"PATH": "/a:/b"}
	e2 := Env{"PATH": "/b:/a"}

	got := renderEnvDiff(BuildEnvDiff(e1, e2), plainDiffPalette)
	want := `~PATH
  - /a:/b
  + /b:/a
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderEnvDiffEmpty(t *testing.T) {
	if got := renderEnvDiff(NewEnvDiff(), plainDiffPalette); got != "" {
		t.Errorf("expected empty output, got %q", got)
	}
}

func TestRenderEnvDiffColor(t *testing.T) {
	p := diffPalette{add: "\033[32m", del: "\033[31m", mod: "\033[33m", dim: "\033[2m", reset: "\033[0m"}
	e1 := Env{"FOO": "old"}
	e2 := Env{"FOO": "new", "NEW": "hi", "EMPTY": ""}

	got := renderEnvDiff(BuildEnvDiff(e1, e2), p)
	if !strings.Contains(got, "\033[33m~FOO\033[0m") {
		t.Errorf("missing yellow header in %q", got)
	}
	if !strings.Contains(got, "\033[31m  - \033[0mold") {
		t.Errorf("missing red marker with plain value in %q", got)
	}
	if !strings.Contains(got, "\033[32m+NEW=\033[0mhi") {
		t.Errorf("missing green key with plain value in %q", got)
	}
	if !strings.Contains(got, "\033[2m+EMPTY=\033[0m") {
		t.Errorf("missing dim empty-value entry in %q", got)
	}
}

func TestRenderEnvDiffNixStore(t *testing.T) {
	p := diffPalette{add: "\033[32m", del: "\033[31m", mod: "\033[33m", dim: "\033[2m", nix: "\033[38;2;126;186;228m", name: "\033[36m", version: "\033[35m", reset: "\033[0m"}
	nixPath := "/nix/store/iqq9yz2yrcrzsn52h3vkkz72i92h1zds-go-1.26.8/bin"
	e1 := Env{"PATH": "/usr/bin"}
	e2 := Env{"PATH": "/usr/bin:" + nixPath}

	got := renderEnvDiff(BuildEnvDiff(e1, e2), p)
	want := "\033[33m~PATH (1 added)\033[0m\n" +
		"\033[32m  + \033[0m" +
		"\033[38;2;126;186;228m/nix/store/\033[0m" +
		"\033[2miqq9yz2yrcrzsn52h3vkkz72i92h1zds\033[0m" +
		"-\033[36mgo\033[0m" +
		"-\033[35m1.26.8\033[0m" +
		"/bin\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}

	// no version in the basename: whole basename is the name
	noVer := "/nix/store/iqq9yz2yrcrzsn52h3vkkz72i92h1zds-pkg-a/lib"
	got = renderEnvDiff(BuildEnvDiff(Env{"PATH": "/usr/bin"}, Env{"PATH": "/usr/bin:" + noVer}), p)
	want = "\033[33m~PATH (1 added)\033[0m\n" +
		"\033[32m  + \033[0m" +
		"\033[38;2;126;186;228m/nix/store/\033[0m" +
		"\033[2miqq9yz2yrcrzsn52h3vkkz72i92h1zds\033[0m" +
		"-\033[36mpkg-a\033[0m" +
		"/lib\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}

	// plain palette: no escapes, element rendered as-is
	got = renderEnvDiff(BuildEnvDiff(e1, e2), plainDiffPalette)
	want = "~PATH (1 added)\n  + " + nixPath + "\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderEnvDiffSpaceDelimitedInputs(t *testing.T) {
	pkgA := "/nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-pkg-a"
	pkgB := "/nix/store/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb-pkg-b"
	pkgC := "/nix/store/cccccccccccccccccccccccccccccccc-pkg-c"
	e1 := Env{"nativeBuildInputs": pkgA + " " + pkgB}
	e2 := Env{"nativeBuildInputs": pkgC + " " + pkgB}

	got := renderEnvDiff(BuildEnvDiff(e1, e2), plainDiffPalette)
	want := `~nativeBuildInputs (1 added, 1 removed)
  - ` + pkgA + `
  + ` + pkgC + `
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	if d := listDelimiterFor("nativeBuildInputs"); d != ' ' {
		t.Errorf("expected space delimiter for nativeBuildInputs, got %q", d)
	}
	if d := listDelimiterFor("PATH"); d != ':' {
		t.Errorf("expected ':' delimiter for PATH, got %q", d)
	}
}

func TestRenderEnvDiffStorePathValue(t *testing.T) {
	p := diffPalette{add: "\033[32m", del: "\033[31m", mod: "\033[33m", dim: "\033[2m", nix: "\033[38;2;126;186;228m", name: "\033[36m", version: "\033[35m", reset: "\033[0m"}
	storePath := "/nix/store/iqq9yz2yrcrzsn52h3vkkz72i92h1zds-go-1.26.8"
	highlighted := "\033[38;2;126;186;228m/nix/store/\033[0m" +
		"\033[2miqq9yz2yrcrzsn52h3vkkz72i92h1zds\033[0m" +
		"-\033[36mgo\033[0m-\033[35m1.26.8\033[0m"

	// modified var whose new value is a store path
	e1 := Env{"OUT": "/old"}
	e2 := Env{"OUT": storePath}
	got := renderEnvDiff(BuildEnvDiff(e1, e2), p)
	want := "\033[33m~OUT\033[0m\n" +
		"\033[31m  - \033[0m/old\n" +
		"\033[32m  + \033[0m" + highlighted + "\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}

	// added var whose value is a store path
	got = renderEnvDiff(BuildEnvDiff(Env{}, e2), p)
	want = "\033[32m+OUT=\033[0m" + highlighted + "\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}

	// plain palette: value rendered unchanged
	got = renderEnvDiff(BuildEnvDiff(Env{}, e2), plainDiffPalette)
	if want := "+OUT=" + storePath + "\n"; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSplitStoreName(t *testing.T) {
	cases := []struct{ in, name, version string }{
		{"go-1.26.8", "go", "1.26.8"},
		{"pkg-a", "pkg-a", ""},
		{"my-pkg-2.0-rc1", "my-pkg", "2.0-rc1"}, // version starts at first dash-digit
		{"foo-1.2.3", "foo", "1.2.3"},
	}
	for _, c := range cases {
		name, version := splitStoreName(c.in)
		if name != c.name || version != c.version {
			t.Errorf("splitStoreName(%q) = %q, %q; want %q, %q", c.in, name, version, c.name, c.version)
		}
	}
}

func TestIsListVar(t *testing.T) {
	for _, key := range []string{
		"PATH", "MANPATH", "CDPATH", "PYTHONPATH", "GOPATH", "RUBYLIB",
		"buildInputs", "nativeBuildInputs", "propagatedBuildInputs", "propagatedNativeBuildInputs",
		"depsBuildBuild", "depsBuildTarget", "depsHostHost", "depsTargetTarget",
		"depsBuildBuildPropagated", "depsBuildTargetPropagated", "depsHostHostPropagated", "depsTargetTargetPropagated",
		"checkInputs", "installCheckInputs", "nativeCheckInputs", "nativeInstallCheckInputs",
	} {
		if !isListVar(key) {
			t.Errorf("expected %s to be a list var", key)
		}
	}
	for _, key := range []string{"HOME", "EDITOR", "PATHO", "PATHOS"} {
		if isListVar(key) {
			t.Errorf("expected %s to not be a list var", key)
		}
	}
}

func TestDiffList(t *testing.T) {
	added, removed := diffList([]string{"/a", "/b", "/c"}, []string{"/c", "/d", "/a"})
	if strings.Join(added, ",") != "/d" || strings.Join(removed, ",") != "/b" {
		t.Errorf("got added=%v removed=%v", added, removed)
	}
}

func TestSplitList(t *testing.T) {
	got := splitList("/a::/b:", ':')
	if strings.Join(got, ",") != "/a,/b" {
		t.Errorf("got %v", got)
	}
}

func TestLoadDotenvFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	content := "# comment\nFOO=bar\nexport BAZ=\"qux quux\"\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	base := Env{"FOO": "old", "KEEP": "1"}
	loaded, err := loadDotenvFile(path, base)
	if err != nil {
		t.Fatal(err)
	}
	if loaded["FOO"] != "bar" || loaded["BAZ"] != "qux quux" || loaded["KEEP"] != "1" {
		t.Errorf("unexpected loaded env: %v", loaded)
	}
	if base["FOO"] != "old" {
		t.Errorf("base env was mutated: %v", base)
	}
}
