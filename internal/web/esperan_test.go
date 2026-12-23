package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// «Esperan respuesta» junta lo que lleva más de unos días sin que conteste la casa, y es solo de quien mantiene.
func TestEsperanRespuesta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'public' WHERE org_id = $1 AND slug = 'jig'`, org.ID); err != nil {
		t.Fatal(err)
	}
	nueva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "nueva", DisplayName: "Nueva"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, nueva.ID)
	form := url.Values{"categoria": {"general"}, "titulo": {"Algo que nadie miró"}, "texto": {"Hola a todos."}}
	if w := e.post(t, "/equipo/jig/discusiones", form, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir: %d %.300s", w.Code, w.Body.String())
	}
	if w := e.get(t, "/equipo/jig/esperan"); w.Code != http.StatusForbidden {
		t.Errorf("quien no mantiene: %d", w.Code)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE discussions SET created_at = now() - interval '10 days' WHERE title = 'Algo que nadie miró'`); err != nil {
		t.Fatal(err)
	}
	var ana uuid.UUID
	if err := e.pool(t).QueryRow(ctx, `SELECT id FROM users WHERE handle = 'ana'`).Scan(&ana); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, ana)
	expect(t, e.get(t, "/equipo/jig/esperan"), 200, "Algo que nadie miró", "Primera contribución")
	if b := expect(t, e.get(t, "/equipo/jig/esperan?dias=30"), 200, "Nada espera respuesta"); strings.Contains(b, "Algo que nadie miró") {
		t.Error("todavía no lleva 30 días")
	}
}

// Las colas de quien mantiene salen en la misma lista: ofrecimientos, reportes, sugerencias a la wiki y textos retenidos.
func TestEsperanRespuestaJuntaLasColas(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := m.pool(t).Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/ofrecimientos/buscar", url.Values{"activo": {"si"}}), http.StatusSeeOther)
	expect(t, m.other.cpost(t, "/equipo/jig/ofrecimientos", url.Values{"texto": {"Puedo ayudar"}, "area": {"pruebas"}}), http.StatusSeeOther)
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/primera-contribucion", url.Values{"estado": {"encender"}}), http.StatusSeeOther)
	m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"zzretenido titulo"}, "body": {"cuerpo"}})
	exec(`INSERT INTO reports (target_kind, target_id, target_label, project_id, reason) VALUES ('project', $1, 'jig', $2, 'spam')`,
		m.proj.ID.String(), m.proj.ID)
	exec(`INSERT INTO wiki_suggestions (project_id, number, title, body, owner_id, author_id, author_kind, author_name)
		VALUES ($1, 1, 'zzpagina sugerida', 'Texto', $2, $2, 'person', 'beto')`, m.proj.ID, m.beto.ID)

	if b := expect(t, m.owner.get(t, "/equipo/jig/esperan"), 200, "Nada espera respuesta"); strings.Contains(b, "zzretenido") {
		t.Error("lo de hoy todavía no lleva 7 días")
	}
	for _, table := range []string{"help_offers", "held_contributions", "reports", "wiki_suggestions"} {
		exec(`UPDATE ` + table + ` SET created_at = now() - interval '10 days'`)
	}
	expect(t, m.owner.get(t, "/equipo/jig/esperan"), 200, "Se ofrece a ayudar en pruebas", "/equipo/jig/ofrecimientos",
		"zzretenido titulo", "/equipo/jig/en-espera", "Reporte: Spam o ruido", "/equipo/jig/moderacion",
		"zzpagina sugerida", "/equipo/jig/wiki/-/sugerencias/1")
	// Lo mismo, en «Todo lo que espera de ti».
	expect(t, m.owner.get(t, "/por-revisar?de=todo"), 200, "Se ofrece a ayudar en pruebas", "zzretenido titulo", "Reporte: Spam o ruido",
		"zzpagina sugerida", "Ofrecimientos de ayuda", "Sugerencias a la wiki")
	if b := body(m.other.get(t, "/por-revisar?de=todo")); strings.Contains(b, "Reporte: Spam o ruido") || strings.Contains(b, "zzpagina sugerida") {
		t.Error("quien no mantiene ve las colas")
	}
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		if w := who.get(t, "/equipo/jig/esperan"); w.Code != http.StatusForbidden {
			t.Errorf("%s no ve la lista: %d", name, w.Code)
		}
	}
}
