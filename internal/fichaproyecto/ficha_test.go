package fichaproyecto

import (
	"slices"
	"strings"
	"testing"
)

func TestBuild(t *testing.T) {
	files := map[string]string{
		"jig.toml":                  "[commands]\ntest = \"make test\" # batería\ncheck = 'go vet ./...'\nbuild = \"\"\"\nx\n\"\"\"\n[verify]\ncommand = \"bash \\\"t.sh\\\"\"\n",
		"go.mod":                    "module x\n",
		"LICENSE":                   "",
		"AGENTS.md":                 "a",
		"README.md":                 "r",
		"docs/CLAUDE.md":            "c",
		"web/package.json":          `{"scripts":{"test":"rm -rf /","dev":"x"}}`,
		"web/pnpm-lock.yaml":        "",
		"web/app.js":                "let a = 1\n",
		"node_modules/x/AGENTS.md":  "no",
		"a b/Makefile":              "test:\n\techo\n",
		"internal/a.go":             "package a\n",
		"internal/deeper/README.md": "x",
		"third_party/z/COPYING":     "",
	}
	var list []File
	for p, body := range files {
		list = append(list, File{Path: p, Size: int64(len(body))})
	}
	c := Build(list, func(p string, max int) ([]byte, bool) {
		b, ok := files[p]
		return []byte(b), ok && len(b) <= max
	})
	if c.Files != len(files) || c.License == nil || c.License.Label != "vacía" {
		t.Fatalf("%+v", c)
	}
	if len(c.OtherLicenses) != 1 || c.OtherLicenses[0] != (ProjectLicense{File: "third_party/z/COPYING", Label: "vacía"}) {
		t.Fatalf("otras licencias: %+v", c.OtherLicenses)
	}
	if want := []string{"AGENTS.md", "docs/CLAUDE.md", "README.md", "jig.toml"}; !slices.Equal(c.Guides, want) {
		t.Fatalf("guías: %v", c.Guides)
	}
	var got []string
	for _, x := range c.Commands {
		got = append(got, x.Kind+"="+x.Run)
	}
	all := strings.Join(got, ";")
	want := `test=make test;check=go vet ./...;verify=bash "t.sh";build=go build ./...;test=go test ./...;test=cd web && pnpm run test`
	if all != want {
		t.Fatalf("órdenes: %s", all)
	}
	if last := c.Dirs[len(c.Dirs)-1]; last.Path != "node_modules" || !last.External {
		t.Fatalf("lo externo va al final: %+v", c.Dirs)
	}
}
