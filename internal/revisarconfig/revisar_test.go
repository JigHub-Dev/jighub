package revisarconfig

import (
	"fmt"
	"strings"
	"testing"
)

func check(files map[string]string, categories []string) (ConfigReport, string) {
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	r := Check(Input{Paths: paths, Tip: 10, Categories: categories, Read: func(p string, max int) ([]byte, bool) {
		b, ok := files[p]
		return []byte(b), ok && len(b) <= max
	}})
	var all strings.Builder
	for _, p := range r.Problems {
		fmt.Fprintf(&all, "%s:%d %s\n", p.Path, p.Line, p.Message)
	}
	return r, all.String()
}

func TestCleanProject(t *testing.T) {
	r, got := check(map[string]string{
		"CODEOWNERS":                           "* @ana\n",
		".editorconfig":                        "root = true\n[*]\nindent_style = space\nindent_size = 4\n",
		".jighub/ISSUE_TEMPLATE/fallo.md":      "---\nname: Fallo\n---\nx\n",
		".jighub/DISCUSSION_TEMPLATE/ideas.md": "Cuenta\n",
		".jighub/propuesta_template/x.md":      "x\n",
		".jighub/autoria-ignorar":              "# formato\n@3 gofmt\n",
		"main.go":                              "package main\n",
	}, []string{"ideas"})
	if len(r.Problems) != 0 || len(r.Checked) != 6 {
		t.Fatalf("%v\n%s", r.Checked, got)
	}
}

func TestProblemsSayWhereAndWhat(t *testing.T) {
	_, got := check(map[string]string{
		".github/CODEOWNERS":                  "* @ana\n",
		".github/ISSUE_TEMPLATE/a.md":         "x",
		".jighub/issue_templates/a.md":        "x",
		".jighub/welcome.md":                  "x",
		".jighub/otra-cosa":                   "x",
		".jighub/DISCUSSION_TEMPLATE/nada.md": "x\n",
		".jighub/propuesta_template/x.txt":    "x",
		".jighub/autoria-ignorar":             "hola\n@99\n",
		"web/.editorconfig":                   "[*.js\nindent_style = tabs\nroot=true\nsuelto\n",
	}, []string{"ideas"})
	for _, want := range []string{
		".github/CODEOWNERS:0 jighub solo lee el CODEOWNERS de la raíz",
		".github/ISSUE_TEMPLATE/a.md:0 jighub no lee .github/ISSUE_TEMPLATE",
		".jighub/issue_templates/a.md:0 jighub no lee esta carpeta: se llama .jighub/ISSUE_TEMPLATE/",
		".jighub/welcome.md:0 jighub no lee este archivo: se llama .jighub/bienvenida.md",
		".jighub/otra-cosa:0 jighub no lee «otra-cosa»",
		".jighub/DISCUSSION_TEMPLATE/nada.md:0 no hay ninguna categoría «nada»",
		".jighub/propuesta_template/x.txt:0 las plantillas de propuesta son archivos .md",
		".jighub/autoria-ignorar:1 no empieza por un @N",
		".jighub/autoria-ignorar:2 @99 todavía no existe",
		"web/.editorconfig:1 a la sección le falta el ]",
		"web/.editorconfig:2 indent_style es tab o space",
		"web/.editorconfig:4 no es «clave = valor»",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
}
