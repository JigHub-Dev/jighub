package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
)

// path sin line comenta el archivo entero, suelto o con un veredicto; el archivo tiene que estar en la versión.
func TestComentarUnArchivoEnteroDeUnaPropuesta(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	base := "/api/v1/projects/acme/abierto/proposals"

	owner := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment)
	writer := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if code, o, _ := f.send("POST", base, owner, `{"title":"Una","files":[{"path":"docs/Una.md","content":"a\n"}]}`); code != 201 {
		t.Fatalf("proponer: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/comments", writer, `{"body":"va en otra carpeta","path":"docs/Una.md"}`); code != 201 {
		t.Fatalf("comentar el archivo: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/comments", writer, `{"body":"x","path":"docs/Otra.md"}`); code != 422 {
		t.Fatalf("archivo que no está: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/verdicts", writer, `{"version":1,"verdict":"request_changes","comments":[{"path":"docs/Otra.md","body":"x"}]}`); code != 422 {
		t.Fatalf("veredicto sobre un archivo que no está: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/verdicts", writer, `{"version":1,"verdict":"request_changes","comments":[{"path":"docs/Una.md","body":"falta el índice"}]}`); code != 201 {
		t.Fatalf("pedir cambios: %d %v", code, o)
	}
	_, _, threads, _ := f.get(base+"/1/comments", owner)
	found := 0
	for _, x := range threads {
		h, _ := x.(map[string]any)
		list, _ := h["comments"].([]any)
		if len(list) == 0 {
			continue
		}
		first, _ := list[0].(map[string]any)
		if a, ok := first["anchor"].(map[string]any); ok && a["path"] == "docs/Una.md" && a["line"] == float64(0) {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("hilos sobre el archivo: %d en %v", found, threads)
	}
}
