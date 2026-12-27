package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/rls"
)

// La página del pedido dice la propuesta sin unir que dice arreglarlo, y a quien no puede ver el proyecto no le llega.
func TestElPedidoDiceLaPropuestaQueEspera(t *testing.T) {
	w := newWikiEnv(t)
	ctx := rls.Maintenance(context.Background(), "prueba: la propuesta de un pedido")
	w.as(w.ana)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"texto"}}), http.StatusSeeOther)
	const page = "/equipo/jig/pedido/1"
	if res := w.get(t, page); res.Code != http.StatusOK || strings.Contains(res.Body.String(), "Hay una propuesta esperando") {
		t.Fatalf("sin propuesta: %d", res.Code)
	}
	if _, err := w.pl.Exec(ctx, `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_name)
		VALUES ($1, 9, 'fixes #1 con un borde', 1, 'user', 'leo')`, w.project.ID); err != nil {
		t.Fatal(err)
	}
	got := w.get(t, page).Body.String()
	for _, want := range []string{"Hay una propuesta esperando", `/equipo/jig/propuestas/9"`, "con un borde"} {
		if !strings.Contains(got, want) {
			t.Errorf("con propuesta falta %q", want)
		}
	}
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	if res := w.as(w.leo).get(t, page); res.Code == http.StatusOK || strings.Contains(res.Body.String(), "con un borde") {
		t.Errorf("privado, sin rol: %d", res.Code)
	}
}
