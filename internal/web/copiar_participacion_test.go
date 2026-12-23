package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// Copiar la participación deja en el destino los topes de abiertos y apartar tareas del origen; la vista previa no cambia nada.
func TestCopiarTopesYApartarTareas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'otro', 'otro', 'otro', 'private' FROM organizations WHERE slug = 'equipo'`)
	e.sql(t, `INSERT INTO project_interaction (project_id, open_issues_max, open_discussions_max, claims_enabled, claims_days, claims_max)
		SELECT id, 4, 2, true, 9, 3 FROM projects WHERE slug = 'jig'`)
	const path = "/orgs/equipo/copiar-ajustes"
	const copied = `SELECT count(*) FROM project_interaction i JOIN projects p ON p.id = i.project_id
		WHERE p.slug = 'otro' AND i.open_issues_max = 4 AND i.open_proposals_max = 0 AND i.open_discussions_max = 2
			AND i.claims_enabled AND i.claims_days = 9 AND i.claims_max = 3`

	form := url.Values{"origen": {"jig"}, "destino": {"otro"}, "que": {"participation"}}
	b := body(e.cpost(t, path, form))
	for _, want := range []string{"Topes de abiertos: issues 4, propuestas sin tope, discusiones 2", "Apartar tareas: encendido, 9 días y 3 a la vez"} {
		if !strings.Contains(b, want) {
			t.Errorf("la vista previa no dice %q", want)
		}
	}
	if e.cuenta(t, copied) != 0 {
		t.Fatal("la vista previa cambió algo")
	}
	form.Set("aplicar", "si")
	e.cpost(t, path, form)
	if e.cuenta(t, copied) != 1 {
		t.Fatal("no se copiaron los topes y apartar tareas")
	}
}
