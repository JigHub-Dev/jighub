package community_test

import "testing"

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
	got, err := e.svc.Similar(e.ctx, e.proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ProjectSlug != "dos" || got[0].Shared != 2 || got[1].ProjectSlug != "uno" {
		t.Fatalf("solo públicos y listados, el de más temas primero: %+v", got)
	}
}
