package api_test

import (
	"testing"

	"jighub/internal/analysis"
	"jighub/internal/api"
	"jighub/internal/authz"
)

func TestAnalisisCoberturaXML(t *testing.T) {
	f := setup(t)
	trees := 0
	f.a.SetTools(api.Tools{Analysis: &analysis.Service{Q: f.q, Pool: f.pool}, JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		if op != "tree" {
			return nil, "NotFound"
		}
		trees++
		if args["path"] == "src" {
			return map[string]any{"entries": []any{map[string]any{"name": "a.py", "path": "src/a.py", "kind": "file"}}}, ""
		}
		return map[string]any{"entries": []any{map[string]any{"name": "src", "path": "src", "kind": "dir"}}}, ""
	})})
	f.seedTrunk(t, f.pub, 1)
	ci := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks)
	rd := f.token(t, f.ana, f.ana, authz.ProjectRead)
	up := "/api/v1/projects/acme/abierto/changes/1/analysis/coverage?format="
	doc := `<coverage><sources><source>/home/ci/repo/src</source></sources><packages><package><classes>` +
		`<class filename="a.py"><lines><line number="1" hits="1"/></lines></class>` +
		`<class filename="no.py"><lines><line number="1" hits="0"/></lines></class></classes></package></packages></coverage>`

	// Sin permiso no se lee el informe ni se le pregunta nada a jig.
	if code, _, _ := f.send("POST", up+"cobertura", rd, doc); code != 403 || trees != 0 {
		t.Fatalf("sin project.checks: %d, %d listados", code, trees)
	}
	code, obj, _ := f.send("POST", up+"cobertura", ci, doc)
	if code != 201 || obj["results"] != float64(1) || obj["unplaced"] != float64(1) || obj["tool"] != "cobertura" {
		t.Fatalf("enviar: %d %v", code, obj)
	}
	if names, _ := obj["unplaced_files"].([]any); len(names) != 1 || names[0] != "no.py" {
		t.Errorf("sin casar: %v", obj["unplaced_files"])
	}
	// Nada casa: no sustituye al bueno.
	bad := `<coverage><packages><package><classes><class filename="no.py"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>`
	if code, obj, _ := f.send("POST", up+"cobertura", ci, bad); code != 400 {
		t.Fatalf("sin casar: %d %v", code, obj)
	}
	if n := f.analysisRows(t, "analysis_coverage"); n != 1 {
		t.Fatalf("archivos guardados: %d", n)
	}
	for _, q := range []string{"cobertura&source_root=..", "lcov&source_root=src", "clover"} {
		if code, _, _ := f.send("POST", up+q, ci, doc); code != 400 {
			t.Errorf("%s: %d", q, code)
		}
	}
	xxe := `<!DOCTYPE report [<!ENTITY x SYSTEM "file:///etc/passwd">]><report><package name="&x;"/></report>`
	if code, obj, _ := f.send("POST", up+"jacoco", ci, xxe); code != 400 {
		t.Errorf("entidad externa: %d %v", code, obj)
	}
}
