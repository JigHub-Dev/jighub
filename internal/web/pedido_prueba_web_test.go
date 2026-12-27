package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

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

// Las capturas de una prueba reemplazada no vuelven como «lo que te dejó»; lo demás sí, y también una que se volvió a dejar.
func TestLaCapturaDeUnaPruebaViejaNoVuelveComoDejada(t *testing.T) {
	w := newWikiEnv(t)
	ctx := rls.Maintenance(context.Background(), "prueba: capturas de pruebas reemplazadas")
	w.as(w.ana)
	expect(t, w.cpost(t, issuesDeJig, url.Values{"titulo": {"Uno"}, "body": {"texto"}}), http.StatusSeeOther)
	leave := func(name string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := w.pl.QueryRow(ctx, `INSERT INTO request_files (project_id, issue_number, name, bytes, created_by_name, agent)
			VALUES ($1, 1, $2, 1, 'robotito', true) RETURNING id`, w.project.ID, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	old, again, now := leave("vieja.png"), leave("repetida.png"), leave("nueva.png")
	leave("para-ti.txt")
	prove := func(rev int, files ...uuid.UUID) {
		t.Helper()
		var shots []string
		for _, id := range files {
			shots = append(shots, fmt.Sprintf(`{"after":{"id":%q,"name":"x.png","rev":1}}`, id))
		}
		if _, err := w.pl.Exec(ctx, `INSERT INTO request_proofs (project_id, issue_number, rev, what, shots, changes, created_by_name, agent)
			VALUES ($1, 1, $2, 'qué cambia', $3::text::jsonb, '{}', 'robotito', true)`, w.project.ID, rev, "["+strings.Join(shots, ",")+"]"); err != nil {
			t.Fatal(err)
		}
	}
	prove(1, old, again)
	prove(2, now)
	if _, err := w.pl.Exec(ctx, `UPDATE request_files SET rev = 2 WHERE id = $1`, again); err != nil {
		t.Fatal(err)
	}
	res := w.get(t, "/equipo/jig/pedido/1")
	expect(t, res, http.StatusOK)
	got := res.Body.String()
	for name, want := range map[string]bool{"vieja.png": false, "nueva.png": false, "repetida.png": true, "para-ti.txt": true} {
		if strings.Contains(got, name) != want {
			t.Errorf("%s en la página: %v, y tenía que ser %v", name, !want, want)
		}
	}
}
