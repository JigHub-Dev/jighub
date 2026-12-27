package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/rls"
)

// La página de un pedido dice «Sin prueba» si no la hay; con ella enseña su texto (saneado) y el estado, y a quien no puede
// ver el proyecto no le llega nada.
func TestElPedidoEnsenaSuPrueba(t *testing.T) {
	w := newWikiEnv(t)
	ctx := rls.Maintenance(context.Background(), "prueba: la prueba de un pedido")
	w.as(w.ana)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"texto"}}), http.StatusSeeOther)
	const page = "/equipo/jig/pedido/1"
	res := w.get(t, page)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Sin prueba") {
		t.Fatalf("sin prueba: %d", res.Code)
	}
	if _, err := w.pl.Exec(ctx, `INSERT INTO request_proofs (project_id, issue_number, rev, what, try_url, changes, created_by_name, agent)
		VALUES ($1, 1, 1, 'Ya se puede **exportar** <script>alert(1)</script>', 'https://staging.example/x', '{}', 'robotito', true)`, w.project.ID); err != nil {
		t.Fatal(err)
	}
	got := w.get(t, page).Body.String()
	for _, want := range []string{"<strong>exportar</strong>", "https://staging.example/x", "robotito"} {
		if !strings.Contains(got, want) {
			t.Errorf("con prueba falta %q", want)
		}
	}
	if strings.Contains(got, "Sin prueba") || strings.Contains(got, "<script>alert(1)") {
		t.Error("con prueba no dice «sin prueba», y su texto no ejecuta nada")
	}
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	if res := w.as(w.leo).get(t, page); res.Code == http.StatusOK || strings.Contains(res.Body.String(), "exportar") {
		t.Errorf("privado, sin rol: %d", res.Code)
	}
}
