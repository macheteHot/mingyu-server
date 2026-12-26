// Command apidoc-gen regenerates the /api/v1 API documentation artifacts from
// Go source:
//
//	internal/apidocs/openapi.json
//	docs/openapi.yaml
//	docs/api-v1.md
//
// Source of truth is internal/apiv1.AllRoutes() plus the reflected Go DTO
// structs. Run from the repository root or pass -out-dir.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/apidocgen"
)

func main() {
	outDir := flag.String("out-dir", "", "repository root to write generated files into (default: auto-detect repo root from go.mod, otherwise current directory)")
	check := flag.Bool("check", false, "verify generated files are up to date without writing; exit 1 with a diff summary if they differ")
	strict := flag.Bool("strict", false, "treat route metadata warnings as failures")
	flag.Parse()

	res, err := apidocgen.Generate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "apidoc-gen:", err)
		os.Exit(1)
	}
	for _, w := range res.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	if *strict && len(res.Warnings) > 0 {
		fmt.Fprintf(os.Stderr, "apidoc-gen: %d route metadata warning(s) (strict mode)\n", len(res.Warnings))
		os.Exit(1)
	}

	dir := strings.TrimSpace(*outDir)
	if dir == "" {
		dir = findRepoRoot()
	}

	if *check {
		diffs := 0
		for _, artifact := range apidocgen.Artifacts(res) {
			path := filepath.Join(dir, filepath.FromSlash(artifact.Path))
			actual, err := os.ReadFile(path)
			if err != nil {
				if os.IsNotExist(err) {
					fmt.Printf("out of date: %s (missing)\n", artifact.Path)
				} else {
					fmt.Printf("out of date: %s (cannot read: %v)\n", artifact.Path, err)
				}
				diffs++
				continue
			}
			if !bytes.Equal(actual, artifact.Content) {
				fmt.Printf("out of date: %s (%s)\n", artifact.Path, diffSummary(artifact.Content, actual))
				diffs++
			}
		}
		if diffs > 0 {
			fmt.Fprintf(os.Stderr, "apidoc-gen: %d generated file(s) differ; run `go run ./cmd/apidoc-gen` to regenerate\n", diffs)
			os.Exit(1)
		}
		fmt.Println("generated API documentation is up to date")
		return
	}

	for _, artifact := range apidocgen.Artifacts(res) {
		path := filepath.Join(dir, filepath.FromSlash(artifact.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "apidoc-gen: create directory for %s: %v\n", artifact.Path, err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, artifact.Content, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "apidoc-gen: write %s: %v\n", artifact.Path, err)
			os.Exit(1)
		}
		fmt.Printf("wrote %s (%d bytes)\n", artifact.Path, len(artifact.Content))
	}
}

// findRepoRoot walks up from the current directory looking for the mingyu
// Server go.mod so `go run ./cmd/apidoc-gen` works from any subdirectory.
func findRepoRoot() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	dir := cwd
	for {
		data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil && strings.Contains(string(data), "module github.com/macheteHot/mingyu-server") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return cwd
		}
		dir = parent
	}
}

func diffSummary(expected, actual []byte) string {
	expLines := bytes.Split(expected, []byte("\n"))
	actLines := bytes.Split(actual, []byte("\n"))
	first := -1
	max := len(expLines)
	if len(actLines) < max {
		max = len(actLines)
	}
	for i := 0; i < max; i++ {
		if !bytes.Equal(expLines[i], actLines[i]) {
			first = i
			break
		}
	}
	if first < 0 && len(expLines) != len(actLines) {
		first = max
	}
	if first < 0 {
		return fmt.Sprintf("expected %d bytes, got %d bytes", len(expected), len(actual))
	}
	summary := fmt.Sprintf("expected %d lines / %d bytes, got %d lines / %d bytes; first difference at line %d",
		len(expLines), len(expected), len(actLines), len(actual), first+1)
	if first < len(expLines) && first < len(actLines) {
		summary += fmt.Sprintf("\n  expected: %s\n  actual:   %s",
			previewLine(expLines[first]), previewLine(actLines[first]))
	}
	return summary
}

func previewLine(line []byte) string {
	s := strings.TrimRight(string(line), "\r")
	s = strings.ReplaceAll(s, "\t", " ")
	if len(s) > 140 {
		s = s[:137] + "..."
	}
	return s
}
