// Package sdd only checks that AGENTS.md and docs/design/ do not cite files that are gone.
package sdd

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	codeSpan = regexp.MustCompile("`([^`\n]+)`")
	mdLink   = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	// A span counts as a path when it starts in a folder of the tree, or is a known file at the root.
	treePath = regexp.MustCompile(`^(?:(?:cmd|internal|motor|migrations|web|sdk|deploy|scripts|docs|third_party)/[\w./-]*|Makefile|jig\.toml|sqlc\.yaml|go\.mod|SECURITY\.md|\.env\.example|docker-compose\.yml)$`)
)

func TestDesignDocsCiteExistingPaths(t *testing.T) {
	root := filepath.Join("..", "..")
	chapters, err := filepath.Glob(filepath.Join(root, "docs", "design", "*.md"))
	if err != nil || len(chapters) == 0 {
		t.Fatalf("no chapters in docs/design: %v", err)
	}
	cited := 0
	for _, file := range append(chapters, filepath.Join(root, "AGENTS.md")) {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		name, _ := filepath.Rel(root, file)
		check := func(written, target string) {
			cited++
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(target))); err != nil {
				t.Errorf("%s cites %q, which does not exist", filepath.ToSlash(name), written)
			}
		}
		for _, m := range codeSpan.FindAllStringSubmatch(string(text), -1) {
			if treePath.MatchString(m[1]) {
				check(m[1], m[1])
			}
		}
		for _, m := range mdLink.FindAllStringSubmatch(string(text), -1) {
			target, _, _ := strings.Cut(m[1], "#")
			if target == "" || strings.Contains(target, "://") {
				continue
			}
			check(m[1], path.Join(path.Dir(filepath.ToSlash(name)), target))
		}
	}
	// If the patterns stop matching, the test would pass while checking nothing.
	if cited < 100 {
		t.Fatalf("only %d paths found: the patterns no longer match the documents", cited)
	}
}
