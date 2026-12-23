package community_test

import (
	"testing"
	"time"
)

// A igualdad de temas va primero el que tiene trabajo verificado esta semana, aunque el otro tenga más estrellas.
func TestParecidosPrefiereLoQueSeMueve(t *testing.T) {
	e := newEnv(t)
	base, parado, vivo := e.publico(t, "base"), e.publico(t, "a-parado"), e.publico(t, "z-vivo")
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO stars (project_id, user_id) VALUES ($1, $2)`, parado.ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	e.land(t, vivo, 1, "ana", "ana", "t", time.Hour)
	e.run(t, vivo, time.Minute, true, 1)
	got, err := e.svc.Similar(e.ctx, base.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ProjectSlug != "z-vivo" || got[1].ProjectSlug != "a-parado" {
		t.Fatalf("parecidos: %+v", got)
	}
}

func TestParecidosSoloPublicosYPorTemas(t *testing.T) {
	e := newEnv(t)
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`UPDATE projects SET topics = '{agentes,go}', visibility = 'public', listed = true WHERE id = $1`, e.proj.ID)
	mustExec(`INSERT INTO projects (org_id, slug, name, visibility, listed, topics, jigd_project)
		SELECT org_id, v.slug, v.slug, v.vis, v.listed, v.topics::text[], v.slug FROM projects,
		(VALUES ('dos', 'public', true, '{agentes,go}'), ('uno', 'public', true, '{go}'), ('secreto', 'private', true, '{agentes,go}'),
		        ('sin-listar', 'public', false, '{agentes,go}'), ('ajeno', 'public', true, '{rust}')) AS v(slug, vis, listed, topics)
		WHERE projects.id = $1`, e.proj.ID)
	// En cuarentena o en duda con jig no salen, aunque sigan siendo públicos.
	mustExec(`INSERT INTO projects (org_id, slug, name, visibility, listed, topics, jigd_project, quarantined_at, jigd_doubt_ms)
		SELECT org_id, v.slug, v.slug, 'public', true, '{agentes,go}', v.slug, v.q, v.d FROM projects,
		(VALUES ('apartado', now(), NULL::bigint), ('en-duda', NULL::timestamptz, 1::bigint)) AS v(slug, q, d)
		WHERE projects.id = $1`, e.proj.ID)
	got, err := e.svc.Similar(e.ctx, e.proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ProjectSlug != "dos" || got[0].Shared != 2 || got[1].ProjectSlug != "uno" {
		t.Fatalf("solo públicos y listados, el de más temas primero: %+v", got)
	}
}
