package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Por celdas: el CSV nuevo de una propuesta sale por filas, con los mismos permisos que su diff, y pide token.
func TestDiffPorCeldasDeUnaPropuesta(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	base := "/api/v1/projects/acme/abierto/proposals"
	if code, o, _ := f.send("POST", base, tok, `{"title":"Precios","files":[{"path":"precios.csv","content":"id,nombre\n1,pan\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	code, o, _, _ := f.get(base+"/1/diff?cells=true&path=precios.csv", tok)
	table, _ := o["table"].(map[string]any)
	if code != 200 || o["kind"] != "tabla" || o["version"] != float64(1) || table == nil || table["added"] != float64(1) {
		t.Fatalf("celdas: %d %v", code, o)
	}
	for query, want := range map[string]int{"?cells=true&path=otro.csv": 404, "?cells=true&path=precios.txt": 400, "?cells=true": 400} {
		if code, _, _, _ := f.get(base+"/1/diff"+query, tok); code != want {
			t.Fatalf("%s: %d, se esperaba %d", query, code, want)
		}
	}
	if code, o, _, _ := f.get(base+"/1/diff?cells=true&path=precios.csv", ""); code != 401 {
		t.Fatalf("sin token: %d %v", code, o)
	}
}

// El diff entero: en un proyecto público lo lee cualquiera; en uno privado, solo quien puede leer la propuesta.
func TestDiffDeUnaPropuesta(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	fuera, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "ajena", DisplayName: "Ajena"})
	if err != nil {
		t.Fatal(err)
	}
	ajena := f.token(t, fuera, fuera, authz.ProjectRead)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	for _, proj := range []string{"abierto", "cerrado"} {
		base := "/api/v1/projects/acme/" + proj + "/proposals"
		if code, o, _ := f.send("POST", base, tok, `{"title":"Guía","files":[{"path":"docs/guia.md","content":"# Guía\n"},{"path":"logo.bin","content_base64":"AAEC"}]}`); code != 201 {
			t.Fatalf("%s: crear: %d %v", proj, code, o)
		}
		code, o, _, _ := f.get(base+"/1/diff", tok)
		diff, _ := o["diff"].(string)
		if code != 200 || o["version"] != float64(1) || !strings.Contains(diff, "diff --git a/docs/guia.md b/docs/guia.md") || !strings.Contains(diff, "+# Guía") {
			t.Fatalf("%s: diff: %d %v", proj, code, o)
		}
		if left, _ := o["omitted"].([]any); len(left) != 1 || left[0] != "logo.bin" {
			t.Fatalf("%s: lo que no va en el diff: %v", proj, o["omitted"])
		}
		if code, _, _, _ := f.get(base+"/9/diff", tok); code != 404 {
			t.Fatalf("%s: no existe: %d", proj, code)
		}
	}
	abierto, cerrado := "/api/v1/projects/acme/abierto/proposals/1/diff", "/api/v1/projects/acme/cerrado/proposals/1/diff"
	if code, o, _, _ := f.get(abierto, ""); code != 200 {
		t.Fatalf("público sin cuenta: %d %v", code, o)
	}
	for _, quien := range []string{"", ajena} {
		code, o, _, _ := f.get(cerrado, quien)
		if code == 200 || o["diff"] != nil {
			t.Fatalf("privado, sin permiso (%q): %d %v", quien, code, o)
		}
	}
}

// Con since sale solo lo que cambió desde esa versión; desde la última revisada, sin revisión ninguna, se dice.
func TestDiffDeUnaPropuestaDesdeUnaVersion(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	base := "/api/v1/projects/acme/abierto/proposals"
	if code, o, _ := f.send("POST", base, tok, `{"title":"Guía","files":[{"path":"docs/guia.md","content":"# Guía\n"},{"path":"docs/igual.md","content":"igual\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/versions", tok, `{"version":1,"files":[{"path":"docs/guia.md","content":"# Guía\ndos\n"},{"path":"docs/igual.md","content":"igual\n"}]}`); code != 200 {
		t.Fatalf("versión 2: %d %v", code, o)
	}
	code, o, _, _ := f.get(base+"/1/diff?since=1", tok)
	diff, _ := o["diff"].(string)
	if code != 200 || o["since"] != float64(1) || o["version"] != float64(2) || !strings.Contains(diff, "+dos") || strings.Contains(diff, "igual.md") {
		t.Fatalf("desde la 1: %d %v", code, o)
	}
	if code, o, _, _ := f.get(base+"/1/diff?since=2", tok); code != 200 || o["diff"] != "" {
		t.Fatalf("desde la actual: %d %v", code, o)
	}
	for query, want := range map[string]int{"?since=3": 400, "?since=0": 400, "?since=x": 400, "?since=review": 409} {
		if code, o, _, _ := f.get(base+"/1/diff"+query, tok); code != want {
			t.Fatalf("%s: %d %v", query, code, o)
		}
	}
	if code, _, _, _ := f.get(base+"/1/diff?since=1", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
}

// El veredicto con comentarios por línea: entra todo junto, y una línea que no está en el diff no deja guardar nada.
func TestVeredictoConComentariosPorLineaPorAPI(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	revisora, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "revisora", DisplayName: "Revisora"})
	if err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	suyo := f.token(t, revisora, revisora, authz.ProjectRead, authz.ProjectComment)
	base := "/api/v1/projects/acme/abierto/proposals"
	if code, o, _ := f.send("POST", base, tok, `{"title":"Guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/verdicts", suyo, `{"version":1,"verdict":"request_changes","comments":[{"path":"docs/guia.md","line":9,"body":"?"}]}`); code != 422 {
		t.Fatalf("línea que no está: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/verdicts", suyo, `{"version":1,"verdict":"request_changes","comments":[{"path":"docs/guia.md","line":1,"body":"Falta el índice"}]}`); code != 201 {
		t.Fatalf("revisión con comentarios: %d %v", code, o)
	}
}
