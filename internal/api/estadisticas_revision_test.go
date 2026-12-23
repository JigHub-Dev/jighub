package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
)

// Las métricas de revisión son de los miembros: con un cambio entrado que nadie miró, se cuenta como sin revisar.
func TestMetricasDeRevision(t *testing.T) {
	f := setup(t)
	f.seedTrunk(t, f.priv, 3)
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	token := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead)

	code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/stats/review?days=7", token)
	if code != 200 {
		t.Fatalf("review: %d %v", code, obj)
	}
	total, _ := obj["totals"].(map[string]any)
	lands, _ := total["lands"].(map[string]any)
	if lands["entered"] != float64(3) || lands["unreviewed"] != float64(3) || lands["reviewed_after"] != float64(0) {
		t.Errorf("cambios: %v", total)
	}
	code, out := jhDe(t, base, token)("estadisticas", "revision", "acme/cerrado")
	if code != 0 || !strings.Contains(out, "sin revisar 3") {
		t.Errorf("jh estadisticas revision: %d %s", code, out)
	}
	if code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/stats/review", ""); code != 401 && code != 404 {
		t.Errorf("anónimo en privado: %d %v", code, obj)
	}
}

// Una propuesta con cambios pedidos espera a quien la escribió, y sale entre las que más llevan.
func TestPropuestasEsperandoEnLasMetricas(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	base := "/api/v1/projects/acme/abierto"

	owner := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	writer := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if code, o, _ := f.send("POST", base+"/proposals", owner, `{"title":"Una","files":[{"path":"docs/Una.md","content":"a\n"}]}`); code != 201 {
		t.Fatalf("proponer: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/proposals/1/verdicts", writer, `{"version":1,"verdict":"request_changes","body":"falta el índice"}`); code != 201 {
		t.Fatalf("pedir cambios: %d %v", code, o)
	}
	code, o, _, _ := f.get(base+"/stats/review?days=7", owner)
	if code != 200 {
		t.Fatalf("review: %d %v", code, o)
	}
	waiting, _ := o["waiting"].(map[string]any)
	list, _ := waiting["proposals"].([]any)
	if waiting["open"] != float64(1) || waiting["on_people"] != float64(1) || len(list) != 1 {
		t.Fatalf("esperando: %v", waiting)
	}
	first, _ := list[0].(map[string]any)
	on, _ := first["waiting_on"].([]any)
	if len(on) != 1 {
		t.Fatalf("turnos: %v", first)
	}
	if turn, _ := on[0].(map[string]any); turn["role"] != "author" || turn["kind"] != "person" || turn["who"] == "" {
		t.Errorf("turno: %v", turn)
	}
}
