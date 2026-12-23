package api_test

import (
	"slices"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
)

// Con since el resumen dice solo lo que cambió desde esa versión: lo que las dos tocan (comparado entre ellas) y lo que es
// nuevo en la actual (tal como se guardó).
func TestResumenDeUnaPropuestaDesdeUnaVersion(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs, JD: fakeJigd(t, func(string, map[string]any) (any, string) { return nil, "NotFound" })})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	base := "/api/v1/projects/acme/abierto/proposals"
	if code, o, _ := f.send("POST", base, tok, `{"title":"Funciones","files":[{"path":"p/nuevo.go","content":"package p\n\nfunc A() {}\n\nfunc Quitar() {}\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/versions", tok, `{"version":1,"files":[{"path":"p/nuevo.go","content":"package p\n\nfunc A() { _ = 1 }\n\nfunc B() {}\n"},{"path":"p/otro.go","content":"package p\n\nfunc C() {}\n"}]}`); code != 200 {
		t.Fatalf("versión 2: %d %v", code, o)
	}

	code, o, _, _ := f.get(base+"/1/review-summary?since=1", tok)
	if code != 200 || o["since"] != float64(1) || o["version"] != float64(2) || o["files_total"] != float64(2) {
		t.Fatalf("desde la 1: %d %v", code, o)
	}
	got := map[string][]string{}
	files, _ := o["files"].([]any)
	for _, x := range files {
		file, _ := x.(map[string]any)
		path, _ := file["path"].(string)
		defs, _ := file["definitions"].([]any)
		for _, y := range defs {
			d, _ := y.(map[string]any)
			what, _ := d["what"].(string)
			name, _ := d["name"].(string)
			got[path] = append(got[path], what+" "+name)
		}
		if file["not_analyzed"] != nil || file["mixed"] != nil {
			t.Errorf("%s: %v", path, file)
		}
	}
	if !slices.Equal(got["p/nuevo.go"], []string{"removed Quitar", "changed A", "added B"}) || !slices.Equal(got["p/otro.go"], []string{"added C"}) {
		t.Errorf("definiciones: %v", got)
	}

	if code, o, _, _ := f.get(base+"/1/review-summary?since=2", tok); code != 200 || o["since"] != float64(2) || o["files_total"] != float64(0) {
		t.Fatalf("desde la actual: %d %v", code, o)
	}
	for query, want := range map[string]int{"?since=3": 400, "?since=0": 400, "?since=x": 400, "?since=review": 409} {
		if code, o, _, _ := f.get(base+"/1/review-summary"+query, tok); code != want {
			t.Fatalf("%s: %d %v", query, code, o)
		}
	}
	if code, _, _, _ := f.get(base+"/1/review-summary?since=1", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
}
