package issues

import (
	"strings"
	"testing"
)

func TestCheckTemplates(t *testing.T) {
	files := map[string]string{
		".jighub/ISSUE_TEMPLATE/bien.md":    "---\nname: Bien\n---\ntexto\n",
		".jighub/ISSUE_TEMPLATE/mal.yml":    "nombre: X\n",
		".jighub/ISSUE_TEMPLATE/notas.txt":  "x",
		".jighub/ISSUE_TEMPLATE/config.yml": "blank_issues_enabled: quizá\n",
	}
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	got := map[string]string{}
	for _, w := range CheckTemplates(paths, func(p string) ([]byte, bool) { return []byte(files[p]), true }) {
		got[w.Source] = strings.Join(w.Problems, "; ")
	}
	if len(got) != 3 || got[".jighub/ISSUE_TEMPLATE/bien.md"] != "" || got[".jighub/ISSUE_TEMPLATE/mal.yml"] == "" || got[".jighub/ISSUE_TEMPLATE/notas.txt"] == "" {
		t.Fatalf("%v", got)
	}
}
