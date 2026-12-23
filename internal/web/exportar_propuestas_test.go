package web_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// El archivo lleva de una propuesta su cadena, reparto, etiquetas, responsables, enlaces y vistos buenos (como historia), de
// una versión si está retirada o programada y de dónde viene, y las reglas de los troncos.
func TestExportarPropuestasVersionesYTroncos(t *testing.T) {
	e := exportEnv(t)
	ana := mustUser(t, e, "ana")
	const jig = ` FROM projects WHERE slug = 'jig'`
	e.sql(t, `INSERT INTO trunk_settings (project_id, per_owner, principal_purpose, protected_markers)
		SELECT id, 3, 'lo de todos', '{estable}'`+jig)
	for _, n := range []int{1, 2} {
		e.sql(t, `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name)
			SELECT id, $2, 'Propuesta', 1, 'user', $1, 'ana'`+jig, ana.ID, n)
	}
	e.sql(t, `UPDATE proposals SET below_number = 1, below_rev = 1, split_group = '00000000-0000-0000-0000-0000000000aa' WHERE number = 2`)
	e.sql(t, `INSERT INTO labels (org_id, project_id, name, color) SELECT org_id, id, 'urgente', 'ff0000'`+jig)
	e.sql(t, `INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by)
		SELECT id, project_id, 'proposal', '2', 'ana' FROM labels WHERE name = 'urgente'`)
	e.sql(t, `INSERT INTO proposal_assignees (project_id, number, name, kind, user_id, assigned_by) SELECT id, 2, 'ana', 'person', $1, 'ana'`+jig, ana.ID)
	e.sql(t, `INSERT INTO conv_links (project_id, subject_kind, subject_key, rel, target_project_id, target_kind, target_key, created_by)
		SELECT id, 'proposal', '2', 'fixes', id, 'issue', '7', 'ana'`+jig)
	e.sql(t, `INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data)
		SELECT id, 'proposal', '2', 'proposal_verdict', 'user', 'beto', '{"verdict":"approve","version":1}'`+jig)

	e.sql(t, `INSERT INTO releases (project_id, tag, tx, title, state, created_by, created_by_id, published_at, withdrawn_at, withdrawn_reason,
			trunk, base_tx, prev_tag, prev_trunk)
		SELECT id, 'v1.0.1', 2, 'v1.0.1', 'published', 'ana', $1, now(), now(), 'rompe el arranque', 'v1', 1, 'v1.0.0', 'principal'`+jig, ana.ID)
	e.sql(t, `INSERT INTO releases (project_id, tag, tx, title, state, created_by, created_by_id, publish_at, publish_by)
		SELECT id, 'v2', 3, 'v2', 'draft', 'ana', $1, now() + interval '1 day', $1`+jig, ana.ID)

	files := e.bajarExportacion(t, e.pedirExportacion(t))

	var p struct {
		Below     int      `json:"encima_de"`
		Split     string   `json:"grupo_de_reparto"`
		Labels    []string `json:"etiquetas"`
		Assignees []string `json:"responsables"`
		Links     []struct {
			Rel string `json:"relacion"`
			Key string `json:"clave"`
		} `json:"enlaces"`
	}
	if err := json.Unmarshal([]byte(files["propuestas/2/propuesta.json"]), &p); err != nil {
		t.Fatal(err)
	}
	if p.Below != 1 || p.Split == "" || len(p.Labels) != 1 || len(p.Assignees) != 1 || len(p.Links) != 1 || p.Links[0].Key != "7" {
		t.Errorf("propuesta: %+v", p)
	}
	if r := files["propuestas/2/revisiones.jsonl"]; !strings.Contains(r, `"que":"proposal_verdict"`) || !strings.Contains(r, `approve`) {
		t.Errorf("vistos buenos: %q", r)
	}
	for name, wants := range map[string][]string{
		"versiones/v1.0.1.json": {`"retirada"`, `rompe el arranque`, `"tronco": "v1"`, `"base": 1`, `"tronco_del_anterior": "principal"`},
		"versiones/v2.json":     {`"publicacion_programada"`, `"borrador": true`},
		"ajustes.json":          {`"lo de todos"`, `estable`},
	} {
		for _, want := range wants {
			if !strings.Contains(files[name], want) {
				t.Errorf("%s sin %s: %s", name, want, files[name])
			}
		}
	}
}
