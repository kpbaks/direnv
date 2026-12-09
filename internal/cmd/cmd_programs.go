package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mattn/go-isatty"
)

const (
	ansiBold   = "\033[1m"
	ansiDim    = "\033[2m"
	ansiRed    = "\033[31m"
	ansiGreen  = "\033[32m"
	ansiYellow = "\033[33m"
)

func colorize(code, s string, enabled bool) string {
	if !enabled {
		return s
	}
	return code + s + clearColor
}

// CmdPrograms is `direnv programs [--json]`
var CmdPrograms = &Cmd{
	Name: "programs",
	Desc: "Reports the programs made available on $PATH by the .envrc, and which of them shadow existing ones",
	Args: []string{"[--json]"},
	Action: cmdWithWarnTimeout(actionWithConfig(func(env Env, args []string, config *Config) error {
		jsonOutput := len(args) > 1 && (args[1] == "--json" || args[1] == "-json")

		previousEnv, err := config.Revert(env)
		if err != nil {
			return fmt.Errorf("Revert() failed: %w", err)
		}

		toLoad := findEnvUp(config.WorkDir, config.LoadDotenv)
		if toLoad == "" {
			if jsonOutput {
				out, _ := json.Marshal(map[string]any{"rc": nil, "added": []any{}, "removed": []any{}})
				fmt.Println(string(out))
			} else {
				fmt.Println("No .envrc or .env found")
			}
			return nil
		}

		newEnv, err := config.EnvFromRC(toLoad, previousEnv)
		if err != nil {
			return err
		}

		report := buildPathReport(toLoad, previousEnv["PATH"], newEnv["PATH"])

		if jsonOutput {
			out, err := json.MarshalIndent(report, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(out))
		} else {
			useColor := config.LogColor && isatty.IsTerminal(os.Stdout.Fd())
			printPathReportPlain(report, useColor)
		}
		return nil
	})),
}

type programEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Dir     string `json:"dir"`
	Shadows string `json:"shadows,omitempty"`
}

type addedDir struct {
	Dir      string         `json:"dir"`
	Programs []programEntry `json:"programs"`
}

type pathReport struct {
	RC      string     `json:"rc"`
	Added   []addedDir `json:"added"`
	Removed []string   `json:"removed"`
}

func buildPathReport(rcPath, beforePath, afterPath string) pathReport {
	added, removed := diffPathDirs(beforePath, afterPath)
	commonPath := strings.Join(commonPathDirs(beforePath, afterPath), ":")

	report := pathReport{RC: rcPath, Added: []addedDir{}, Removed: removed}
	for _, dir := range added {
		listDir := dir
		if listDir == "" {
			// Unix shell semantics: path element "" means "."
			listDir = "."
		}
		names, err := listExecutables(listDir)
		if err != nil {
			logDebug("programs: cannot list %q: %v", dir, err)
			names = nil
		}
		ad := addedDir{Dir: dir, Programs: []programEntry{}}
		for _, name := range names {
			entry := programEntry{Name: name, Path: filepath.Join(listDir, name), Dir: dir}
			if shadow := findShadow(name, commonPath); shadow != "" {
				entry.Shadows = shadow
			}
			ad.Programs = append(ad.Programs, entry)
		}
		report.Added = append(report.Added, ad)
	}
	return report
}

func printPathReportPlain(report pathReport, useColor bool) {
	if len(report.Added) == 0 && len(report.Removed) == 0 {
		fmt.Printf("%s does not change $PATH\n", colorize(ansiDim, report.RC, useColor))
		return
	}
	fmt.Printf("%s changes $PATH:\n", colorize(ansiBold, report.RC, useColor))
	for _, ad := range report.Added {
		fmt.Printf("  %s\n", colorize(ansiGreen, "+ "+displayPathDir(ad.Dir), useColor))
		for _, p := range ad.Programs {
			line := "    " + p.Name
			if p.Shadows != "" {
				line += " " + colorize(ansiYellow, fmt.Sprintf("(shadows %s)", p.Shadows), useColor)
			}
			fmt.Println(line)
		}
	}
	for _, dir := range report.Removed {
		fmt.Printf("  %s\n", colorize(ansiRed, "- "+displayPathDir(dir), useColor))
	}
}

func displayPathDir(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}

func splitPath(pathEnv string) []string {
	if pathEnv == "" {
		return []string{}
	}
	return strings.Split(pathEnv, ":")
}

// diffPathDirs returns the dirs added to and removed from $PATH, preserving
// order of appearance.
func diffPathDirs(before, after string) (added, removed []string) {
	added = []string{}
	removed = []string{}
	beforeSet := make(map[string]bool)
	for _, dir := range splitPath(before) {
		beforeSet[dir] = true
	}
	afterSet := make(map[string]bool)
	for _, dir := range splitPath(after) {
		afterSet[dir] = true
		if !beforeSet[dir] {
			added = append(added, dir)
		}
	}
	for _, dir := range splitPath(before) {
		if !afterSet[dir] {
			removed = append(removed, dir)
		}
	}
	return added, removed
}

// commonPathDirs returns the dirs present in both PATHs, in before-order,
// without duplicates.
func commonPathDirs(before, after string) []string {
	afterSet := make(map[string]bool)
	for _, dir := range splitPath(after) {
		afterSet[dir] = true
	}
	common := []string{}
	seen := make(map[string]bool)
	for _, dir := range splitPath(before) {
		if afterSet[dir] && !seen[dir] {
			common = append(common, dir)
			seen[dir] = true
		}
	}
	return common
}

// listExecutables returns the sorted names of executable files in dir.
func listExecutables(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, entry := range entries {
		if err := findExecutable(filepath.Join(dir, entry.Name())); err == nil {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// findShadow returns the path of an executable named name found in pathEnv,
// or "" if there is none.
func findShadow(name, pathEnv string) string {
	if pathEnv == "" {
		return ""
	}
	if path, err := lookPath(name, pathEnv); err == nil {
		return path
	}
	return ""
}
