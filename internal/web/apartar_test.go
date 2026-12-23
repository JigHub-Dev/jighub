package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Apagado de origen. Encendido por quien mantiene, quien no es del proyecto aparta una tarea para empezar; no la toman dos, el
// tope cuenta a la persona con sus agentes, caduca sola, un comentario la recupera y quien mantiene la puede quitar.
func TestApartarUnaTarea(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	// «Para empezar» solo enseña los proyectos que salen en la galería.
	if _, err := m.pool(t).Exec(ctx, `UPDATE projects SET listed = true WHERE id = $1`, m.proj.ID); err != nil {
		t.Fatal(err)
	}
	m.owner.get(t, "/equipo/jig/etiquetas") // la organización recibe su juego de etiquetas
	label := func(name string) string {
		var id string
		if err := m.pool(t).QueryRow(ctx, `SELECT id::text FROM labels WHERE name = $1 AND project_id IS NULL LIMIT 1`, name).Scan(&id); err != nil {
			t.Fatalf("la etiqueta %q: %v", name, err)
		}
		return id
	}
	// «Para empezar» solo ofrece proyectos listados: sin esto, lo de «no se ofrece» pasaría sin mirar nada.
	if _, err := m.pool(t).Exec(ctx, `UPDATE projects SET listed = true WHERE id = $1`, m.proj.ID); err != nil {
		t.Fatal(err)
	}
	humans, agents := label("buen primer cambio"), label("apto para agentes")
	for _, i := range [][2]string{{"Corregir una tilde", humans}, {"Renombrar una funcion", agents}, {"Ordenar la lista", humans}} {
		expect(t, m.owner.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {i[0]}, "body": {"Detalle."}, "etiqueta": {i[1]}}), http.StatusSeeOther)
	}
	count := func(q string, args ...any) (n int) {
		t.Helper()
		if err := m.pool(t).QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	page := func(who *env, path string) string {
		t.Helper()
		return expect(t, who.get(t, path), http.StatusOK)
	}
	take := func(who *env, n string) {
		t.Helper()
		expect(t, who.cpost(t, "/equipo/jig/issues/"+n+"/apartar", url.Values{}), http.StatusSeeOther)
	}
	anon := &env{h: m.h, q: m.q}

	if strings.Contains(page(m.other, "/equipo/jig/issues/1"), "Quién la lleva") {
		t.Error("apagado no hay caja")
	}
	take(m.other, "1")
	if n := count(`SELECT count(*) FROM issue_claims`); n != 0 {
		t.Fatalf("apagado no se aparta: %d", n)
	}

	on := url.Values{"activo": {"1"}, "dias": {"3"}, "tope": {"1"}}
	expect(t, m.other.cpost(t, "/equipo/jig/moderacion/apartar", on), http.StatusForbidden)
	expect(t, m.agent.cpost(t, "/equipo/jig/moderacion/apartar", on), http.StatusForbidden)
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/apartar", on), http.StatusSeeOther)
	expect(t, m.owner.get(t, "/equipo/jig/moderacion"), http.StatusOK, "Apartar tareas para empezar")
	expect(t, m.other.get(t, "/equipo/jig/issues/1"), http.StatusOK, "Quién la lleva", "Me encargo")
	expect(t, anon.get(t, "/equipo/jig/issues/1"), http.StatusOK, "Entra para apartarla")

	if !strings.Contains(page(anon, "/para-empezar"), "Corregir una tilde") {
		t.Fatal("antes de apartarla se ofrece")
	}
	take(m.other, "1")
	expect(t, m.other.get(t, "/equipo/jig/issues/1"), http.StatusOK, "Soltarla", "beto")
	expect(t, m.owner.get(t, "/equipo/jig/issues/1"), http.StatusOK, "Quitársela")
	if strings.Contains(page(anon, "/para-empezar"), "Corregir una tilde") {
		t.Error("lo apartado no se ofrece")
	}
	if n := count(`SELECT count(*) FROM notifications WHERE kind = 'apartada'`); n != 1 {
		t.Errorf("un aviso a quien mantiene: %d", n)
	}
	take(m.owner, "1")
	if n := count(`SELECT count(*) FROM issue_claims WHERE user_id = $1`, m.beto.ID); n != 1 {
		t.Fatalf("no la toman dos: %d", n)
	}

	// El tope (1) cuenta a beto con sus agentes.
	take(m.other, "3")
	bot, err := m.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ayudante", DisplayName: "ayudante", ResponsibleUserID: &m.beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	helper := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
	helper.sessionFor(t, bot.ID)
	take(helper, "2")
	if n := count(`SELECT count(*) FROM issue_claims`); n != 1 {
		t.Fatalf("el tope es por persona con sus agentes: %d", n)
	}

	// Pasado el plazo se libera sola; un comentario de quien la llevaba la recupera.
	if _, err := m.pool(t).Exec(ctx, `UPDATE issue_claims SET claimed_at = now() - interval '4 days'`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page(anon, "/para-empezar"), "Corregir una tilde") {
		t.Error("lo caducado vuelve a ofrecerse")
	}
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"Sigo con ella."}}), http.StatusSeeOther)
	if strings.Contains(page(anon, "/para-empezar"), "Corregir una tilde") {
		t.Error("con un comentario vuelve a contar")
	}

	// Quien mantiene la quita, y esa persona no la vuelve a tomar.
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/apartar/quitar", url.Values{}), http.StatusForbidden)
	expect(t, m.owner.cpost(t, "/equipo/jig/issues/1/apartar/quitar", url.Values{}), http.StatusSeeOther)
	take(m.other, "1")
	if n := count(`SELECT count(*) FROM issue_claims WHERE removed_at IS NULL`); n != 0 {
		t.Fatalf("quitada no vuelve a quien la tenía: %d", n)
	}

	// Soltarla libera el hueco.
	take(m.other, "3")
	expect(t, m.other.cpost(t, "/equipo/jig/issues/3/apartar/soltar", url.Values{}), http.StatusSeeOther)
	if n := count(`SELECT count(*) FROM issue_claims WHERE removed_at IS NULL`); n != 0 {
		t.Fatalf("soltada: %d", n)
	}

	// Un bloqueo del proyecto la deja sin efecto, y fuera de lo público no hay nada.
	take(m.other, "3")
	if _, err := m.pool(t).Exec(ctx, `INSERT INTO project_blocks (project_id, user_id) VALUES ($1, $2)`, m.proj.ID, m.beto.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, m.owner.get(t, "/equipo/jig/issues/3"), http.StatusOK, "Nadie. Si vas a hacerla")
	if _, err := m.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'private' WHERE id = $1`, m.proj.ID); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page(m.owner, "/equipo/jig/issues/3"), "Quién la lleva") {
		t.Error("en un proyecto privado no hay caja")
	}
}
