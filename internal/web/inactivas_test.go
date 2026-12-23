package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/rls"
)

// Las discusiones sin actividad: apagado no toca nada; encendido avisa, cierra pasado el margen y quien la abrió la reabre.
func TestDiscusionesSinActividad(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña
	form := url.Values{"categoria": {"general"}, "titulo": {"Se quedó quieta"}, "texto": {"Hola."}}
	if w := e.post(t, "/equipo/jig/discusiones", form, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir: %d %.300s", w.Code, w.Body.String())
	}
	state := func() (st string) {
		if err := e.pool(t).QueryRow(ctx, `SELECT state || ':' || coalesce(close_reason, '') FROM discussions WHERE title = 'Se quedó quieta'`).Scan(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	old := func(q string) {
		if _, err := e.pool(t).Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	old(`UPDATE discussions SET last_activity_at = now() - interval '100 days' WHERE title = 'Se quedó quieta'`)
	var project uuid.UUID
	if err := e.pool(t).QueryRow(ctx, `SELECT project_id FROM discussions WHERE title = 'Se quedó quieta'`).Scan(&project); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, "/equipo/jig/ajustes/discusiones-inactivas", url.Values{"dias": {"3"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("plazo corto: %d", w.Code)
	}
	var n int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM discussion_stale_settings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("un plazo de 3 días no vale: %d %v", n, err)
	}
	if w := e.post(t, "/equipo/jig/ajustes/discusiones-inactivas", url.Values{"dias": {"60"}, "cierre": {"14"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d %.300s", w.Code, w.Body.String())
	}
	// El primer repaso solo avisa.
	expect(t, e.get(t, "/equipo/jig/discusiones"), 200, "Se quedó quieta")
	if got := state(); got != "abierta:" {
		t.Fatalf("tras el aviso: %s", got)
	}
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM conv_events WHERE project_id = $1 AND kind = 'discussion_stale'`, project).Scan(&n); err != nil || n != 1 {
		t.Fatalf("aviso: %d %v", n, err)
	}
	// Pasado el margen cierra. La lista solo repasa cada diez minutos: aquí se llama directo.
	old(`UPDATE discussion_stale_settings SET updated_at = now() - interval '60 days'`)
	old(`UPDATE conv_events SET created_at = now() - interval '20 days' WHERE kind = 'discussion_stale'`)
	p, err := e.q.GetProjectByID(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	cv := conv.New(e.pool(t), e.q)
	cv.Register(conv.Kind{Name: "discussion", Label: "discusión", Ref: func(key string) string { return "discusión #" + key }, Path: func(key string) string { return "/discusiones/" + key }})
	cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: "equipo", Slug: p.Slug}
	if _, closed, err := community.New(e.pool(t), e.q).CloseInactive(ctx, p, cv, cp); err != nil || closed != 1 {
		t.Fatalf("cerrar: %d %v", closed, err)
	}
	if got := state(); got != "cerrada:outdated" {
		t.Fatalf("tras el margen: %s", got)
	}
	var mine bool
	if err := e.pool(t).QueryRow(ctx, `SELECT closed_by = author_id FROM discussions WHERE title = 'Se quedó quieta'`).Scan(&mine); err != nil || !mine {
		t.Fatalf("quien la abrió tiene que poder reabrirla: %v %v", mine, err)
	}
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "cerró la discusión como desactualizada")
}

// El trabajo del reloj avisa también en un proyecto cuya lista de discusiones nadie abre. Las propuestas no van en él.
func TestDiscusionesParadasSinAbrirLaLista(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	form := url.Values{"categoria": {"general"}, "titulo": {"Nadie la mira"}, "texto": {"Hola."}}
	if w := e.post(t, "/equipo/jig/discusiones", form, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir: %d %.300s", w.Code, w.Body.String())
	}
	if w := e.post(t, "/equipo/jig/ajustes/discusiones-inactivas", url.Values{"dias": {"60"}, "cierre": {"14"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d %.300s", w.Code, w.Body.String())
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE discussions SET last_activity_at = now() - interval '100 days'`); err != nil {
		t.Fatal(err)
	}
	if err := e.srv.SweepStaleDiscussions(rls.Maintenance(ctx, "prueba: el reloj")); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM conv_events WHERE kind = 'discussion_stale'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("aviso sin abrir la lista: %d %v", n, err)
	}
}
