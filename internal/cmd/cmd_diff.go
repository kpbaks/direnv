package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/direnv/direnv/v2/pkg/dotenv"
	"github.com/mattn/go-isatty"
)

// CmdDiff is `direnv diff [PATH]`
var CmdDiff = &Cmd{
	Name: "diff",
	Desc: `Shows the diff between the environment with and without the .envrc or .env found in PATH.
  A .env file is diffed even when not allowed, as it is parsed and never executed.`,
	Args:   []string{"[PATH]"},
	Action: cmdWithWarnTimeout(actionWithConfig(diffCommand)),
}

func diffCommand(currentEnv Env, args []string, config *Config) (err error) {
	if currentEnv.IsTrue(DIRENV_DISABLE) {
		return nil
	}

	workDir := config.WorkDir
	if len(args) > 1 {
		workDir = args[1]
	}

	toLoad := findEnvUp(workDir, config.LoadDotenv)
	if toLoad == "" {
		fmt.Fprintf(os.Stderr, "direnv diff: no .envrc or .env found in %s or its parents\n", workDir)
		return nil
	}

	base, err := config.Revert(currentEnv)
	if err != nil {
		return fmt.Errorf("Revert() failed: %w", err)
	}

	var loaded Env
	if filepath.Base(toLoad) == ".env" {
		// .env files are parsed by pkg/dotenv, never executed, so it is safe
		// to diff them even when they have not been allowed.
		loaded, err = loadDotenvFile(toLoad, base)
	} else {
		var rc *RC
		rc, err = RCFromPath(toLoad, config)
		if err != nil {
			return err
		}
		if rc.Allowed() != Allowed {
			return fmt.Errorf(notAllowed, rc.Path())
		}
		loaded, err = rc.Load(base)
	}
	if err != nil {
		return err
	}

	diff := BuildEnvDiff(base, loaded)
	out := renderEnvDiff(diff, newDiffPalette(currentEnv, config))
	if out == "" {
		fmt.Fprintln(os.Stderr, "direnv diff: no environment changes")
		return nil
	}
	fmt.Print(out)
	return nil
}

// loadDotenvFile parses a .env file and merges it into base, mirroring what
// `rc.Load` produces for .env files without executing anything.
func loadDotenvFile(path string, base Env) (Env, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	parsed, err := dotenv.Parse(string(data))
	if err != nil {
		return nil, err
	}
	loaded := base.Copy()
	for key, value := range parsed {
		loaded[key] = value
	}
	return loaded, nil
}

// diffPalette holds the ANSI colors used to render a diff. The zero value
// renders plain text.
type diffPalette struct {
	add     string
	del     string
	mod     string
	dim     string
	nix     string
	name    string
	version string
	reset   string
}

var plainDiffPalette = diffPalette{}

func newDiffPalette(env Env, config *Config) diffPalette {
	if env.Fetch("NO_COLOR", "") != "" {
		return plainDiffPalette
	}
	if !config.LogColor || !isatty.IsTerminal(os.Stdout.Fd()) {
		return plainDiffPalette
	}
	return diffPalette{
		add:     "\033[32m",               // green
		del:     errorColor,               // red
		mod:     "\033[33m",               // yellow
		dim:     "\033[2m",                // dim
		nix:     "\033[38;2;126;186;228m", // official Nix light blue #7EBAE4
		name:    "\033[36m",               // cyan
		version: "\033[35m",               // magenta
		reset:   clearColor,
	}
}

func (p diffPalette) paint(color, s string) string {
	if color == "" {
		return s
	}
	return color + s + p.reset
}

// listVarNames is the explicit set of list vars whose names don't end in PATH.
var listVarNames = map[string]bool{
	"RUBYLIB": true,
}

// nixInputsVars are the dependency-list attributes that nixpkgs' mkDerivation
// (pkgs/stdenv/generic/make-derivation.nix) exports as space-delimited lists
// of store paths.
var nixInputsVars = map[string]bool{
	"buildInputs":                 true,
	"nativeBuildInputs":           true,
	"propagatedBuildInputs":       true,
	"propagatedNativeBuildInputs": true,
	"depsBuildBuild":              true,
	"depsBuildBuildPropagated":    true,
	"depsBuildTarget":             true,
	"depsBuildTargetPropagated":   true,
	"depsHostHost":                true,
	"depsHostHostPropagated":      true,
	"depsTargetTarget":            true,
	"depsTargetTargetPropagated":  true,
	"checkInputs":                 true,
	"installCheckInputs":          true,
	"nativeCheckInputs":           true,
	"nativeInstallCheckInputs":    true,
}

// isListVar reports whether the env var holds a delimited list of paths rather
// than a plain string.
func isListVar(key string) bool {
	return strings.HasSuffix(key, "PATH") || listVarNames[key] || nixInputsVars[key]
}

// listDelimiter returns the list separator for path-like env vars.
func listDelimiter() byte {
	if runtime.GOOS == "windows" {
		return ';'
	}
	return ':'
}

// listDelimiterFor returns the list separator for a list var: space for Nix
// *Inputs vars, the OS path separator otherwise.
func listDelimiterFor(key string) byte {
	if nixInputsVars[key] {
		return ' '
	}
	return listDelimiter()
}

func splitList(value string, delim byte) []string {
	var out []string
	for _, elem := range strings.Split(value, string(delim)) {
		if elem != "" {
			out = append(out, elem)
		}
	}
	return out
}

// diffList returns the elements added and removed between two lists,
// preserving order. Reordering shows up as a removal plus an addition.
func diffList(oldList, newList []string) (added, removed []string) {
	inNew := make(map[string]bool, len(newList))
	for _, elem := range newList {
		inNew[elem] = true
	}
	inOld := make(map[string]bool, len(oldList))
	for _, elem := range oldList {
		inOld[elem] = true
	}
	for _, elem := range oldList {
		if !inNew[elem] {
			removed = append(removed, elem)
		}
	}
	for _, elem := range newList {
		if !inOld[elem] {
			added = append(added, elem)
		}
	}
	return added, removed
}

// renderEnvDiff renders an EnvDiff as a human-readable diff, sorted by key.
// DIRENV_* bookkeeping vars are skipped. List vars (see isListVar) are
// rendered element-wise with a summary line.
func renderEnvDiff(diff *EnvDiff, p diffPalette) string {
	seen := make(map[string]bool, len(diff.Prev)+len(diff.Next))
	keys := make([]string, 0, len(diff.Prev)+len(diff.Next))
	for _, m := range []map[string]string{diff.Prev, diff.Next} {
		for key := range m {
			if !seen[key] && !direnvKey(key) {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	sort.Strings(keys)

	var b strings.Builder
	for _, key := range keys {
		oldVal, inPrev := diff.Prev[key]
		newVal, inNext := diff.Next[key]

		if isListVar(key) {
			delim := listDelimiterFor(key)
			added, removed := diffList(splitList(oldVal, delim), splitList(newVal, delim))
			if inPrev && inNext && len(added) == 0 && len(removed) == 0 {
				// same elements, only reordered or differently delimited
				renderModifiedEntry(&b, p, key, oldVal, newVal)
				continue
			}
			sign, color := "+", p.add
			if !inNext {
				sign, color = "-", p.del
			} else if inPrev {
				sign, color = "~", p.mod
			}
			renderListEntry(&b, p, sign, color, key, added, removed)
			continue
		}

		switch {
		case !inPrev:
			renderValueEntry(&b, p, "+", p.add, key, newVal)
		case !inNext:
			renderValueEntry(&b, p, "-", p.del, key, oldVal)
		default:
			renderModifiedEntry(&b, p, key, oldVal, newVal)
		}
	}
	return b.String()
}

// renderValueEntry writes "+KEY=value" or "-KEY=value". The sign, key and "="
// are colored, the value keeps the default terminal color. Multi-line values
// get indented continuation lines.
func renderValueEntry(b *strings.Builder, p diffPalette, sign, color, key, value string) {
	if value == "" {
		color = p.dim
	}
	lines := strings.Split(value, "\n")
	b.WriteString(p.paint(color, sign+key+"=") + highlightStorePath(p, lines[0]) + "\n")
	for _, line := range lines[1:] {
		c := color
		if line == "" {
			c = p.dim
		}
		b.WriteString(p.paint(c, "  "+sign+" ") + highlightStorePath(p, line) + "\n")
	}
}

// renderModifiedEntry writes a "~KEY" header followed by indented "- old" and
// "+ new" lines. Only the markers are colored, values keep the default color.
func renderModifiedEntry(b *strings.Builder, p diffPalette, key, oldVal, newVal string) {
	b.WriteString(p.paint(p.mod, "~"+key) + "\n")
	for _, line := range strings.Split(oldVal, "\n") {
		c := p.del
		if line == "" {
			c = p.dim
		}
		b.WriteString(p.paint(c, "  - ") + highlightStorePath(p, line) + "\n")
	}
	for _, line := range strings.Split(newVal, "\n") {
		c := p.add
		if line == "" {
			c = p.dim
		}
		b.WriteString(p.paint(c, "  + ") + highlightStorePath(p, line) + "\n")
	}
}

// renderListEntry writes a summary line like "~PATH (2 added, 1 removed)"
// followed by one indented line per added/removed element.
func renderListEntry(b *strings.Builder, p diffPalette, sign, color, key string, added, removed []string) {
	var counts []string
	if len(added) > 0 {
		counts = append(counts, fmt.Sprintf("%d added", len(added)))
	}
	if len(removed) > 0 {
		counts = append(counts, fmt.Sprintf("%d removed", len(removed)))
	}
	b.WriteString(p.paint(color, sign+key+" ("+strings.Join(counts, ", ")+")") + "\n")
	for _, elem := range removed {
		renderListElem(b, p, "-", p.del, elem)
	}
	for _, elem := range added {
		renderListElem(b, p, "+", p.add, elem)
	}
}

// nixStoreRe matches /nix/store/<32-char base32 digest>-<basename> paths. The
// digest uses the Nix base32 alphabet (no e, o, t, u).
var nixStoreRe = regexp.MustCompile(`^(/nix/store/)([0-9abcdfghijklmnpqrsvwxyz]{32})-(.+)$`)

// splitStoreName splits a store path basename "name-version" into name and
// version. Following the Nix convention, the version starts at the first
// dash followed by a digit (the package name itself may contain dashes);
// otherwise the whole basename is the name.
func splitStoreName(base string) (name, version string) {
	for i := 0; i < len(base); i++ {
		if base[i] == '-' && i+1 < len(base) && base[i+1] >= '0' && base[i+1] <= '9' {
			return base[:i], base[i+1:]
		}
	}
	return base, ""
}

// highlightStorePath returns s unchanged unless it starts with /nix/store/,
// in which case the store path is highlighted: the "/nix/store/" prefix in the
// official Nix color, the digest dimmed, and the package name and version
// highlighted separately. With a plain palette it returns s unchanged.
func highlightStorePath(p diffPalette, s string) string {
	m := nixStoreRe.FindStringSubmatch(s)
	if m == nil {
		return s
	}
	base, sub := m[3], ""
	if i := strings.IndexByte(base, '/'); i >= 0 {
		base, sub = base[:i], base[i:]
	}
	name, version := splitStoreName(base)
	out := p.paint(p.nix, m[1]) + p.paint(p.dim, m[2]) + "-" + p.paint(p.name, name)
	if version != "" {
		out += "-" + p.paint(p.version, version)
	}
	return out + sub
}

// renderListElem writes one "  + elem" / "  - elem" line. Nix store path
// elements are highlighted via highlightStorePath.
func renderListElem(b *strings.Builder, p diffPalette, sign, color, elem string) {
	b.WriteString(p.paint(color, "  "+sign+" ") + highlightStorePath(p, elem) + "\n")
}
