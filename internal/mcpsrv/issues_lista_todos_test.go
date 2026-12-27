package mcpsrv

import (
	"slices"
	"strings"
	"testing"
)

// Lo que pide list_issues sin proyecto, para la tabla de permisos_test.go.
func init() {
	h := herramientas["list_issues"]
	h.args = append(slices.Clone(h.args), map[string]any{}, map[string]any{"project": "a", "query": "is:vencido"})
	herramientas["list_issues"] = h
}

func TestIssuesEntreProyectosPorMCP(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/issues": `{"data":[{"org":"zzorg","project":"zzweb","number":4,"title":"zzfallo","state":"open","due_on":"2026-12-01","overdue":true,
			"assignees":[{"name":"zzbot","kind":"agent"}]}]}`,
	}, &seen)
	out, err := s.listIssues(ctx, listIssuesInput{Project: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"zzorg/zzweb", "#4 zzfallo", "responsable: ", "vence 2026-12-01 (vencido)"} {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q en:\n%s", w, out)
		}
	}
	if fuera := sellado.ReplaceAllString(out, ""); strings.Contains(fuera, "zz") {
		t.Errorf("texto ajeno fuera de las marcas:\n%s", fuera)
	}
	if want := "GET /api/v1/issues?q=is%3Aopen+org%3Aacme"; len(seen) != 1 || seen[0] != want {
		t.Errorf("pidió %v", seen)
	}
	if _, err := s.listIssues(ctx, listIssuesInput{Project: "dos palabras"}); err == nil {
		t.Error("una organización con espacios se coló")
	}
}

// Cada hallazgo dice cuándo se abrió y cuándo se movió: así se ve lo que lleva tiempo esperando.
func TestBusquedaDeIssuesDiceLasFechas(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/search/issues": `{"data":[{"type":"proposal","org":"o","project":"p","proposal":{"number":2,"title":"zzpropuesta","state":"open",
			"author":"zzautor","created_at":"2026-11-02T10:00:00Z","updated_at":"2026-11-05T10:00:00Z"}}]}`,
	}, &seen)
	out, err := s.searchIssues(ctx, searchIssuesInput{Query: "is:propuesta is:open orden:antiguos"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "abierto 2026-11-02, movido 2026-11-05") {
		t.Errorf("faltan las fechas:\n%s", out)
	}
}
