package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Traer los ajustes del enjambre de otro proyecto: la vista previa dice lo de ahora y lo nuevo sin cambiar nada, solo se copia
// lo elegido, queda en auditoría y quien no puede ver el origen o cambiar el destino no saca ni cambia nada.
// docs/diseno/copiar-ajustes.md.
func TestCopiarAjustesDelEnjambre(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, 'otro', 'otro', 'otro', 'private' FROM organizations WHERE slug = 'equipo'`)
	e.sql(t, `INSERT INTO issue_queue_settings (project_id, lease_hours, per_agent, per_owner, per_project, max_queued, max_tries, clash_wait)
		SELECT id, 4, 2, 5, 7, 40, 2, true FROM projects WHERE slug = 'otro'`)
	e.sql(t, `INSERT INTO agent_question_settings (project_id, ttl_hours, per_agent, per_owner, per_project, per_day_owner)
		SELECT id, 24, 3, 9, 30, 50 FROM projects WHERE slug = 'otro'`)
	e.sql(t, `INSERT INTO stall_alert_settings (project_id, no_land_minutes, red_minutes, revert_percent, repeat_count)
		SELECT id, 60, 0, 50, 4 FROM projects WHERE slug = 'otro'`)
	const path = "/equipo/jig/ajustes/copiar-enjambre"
	const rows = `SELECT (SELECT count(*) FROM issue_queue_settings s JOIN projects p ON p.id = s.project_id WHERE p.slug = 'jig')
		+ (SELECT count(*) FROM agent_question_settings s JOIN projects p ON p.id = s.project_id WHERE p.slug = 'jig')
		+ (SELECT count(*) FROM stall_alert_settings s JOIN projects p ON p.id = s.project_id WHERE p.slug = 'jig')`

	if b := body(e.get(t, path+"?origen=otro")); !strings.Contains(b, `value="otro"`) {
		t.Fatal("el formulario no ofrece el origen")
	}
	all := url.Values{"origen": {"otro"}, "que": {"queue_limits", "queue_clash", "question_limits", "stall_alerts"}}
	b := body(e.cpost(t, path, all))
	for _, want := range []string{"Vista previa", "Cola, horas que dura lo que toma un agente: 2 → 4", "repartirlo diciendo quién está → esperar a que se libere",
		"Preguntas, horas que espera antes de caducar: 72 → 24", "Alertas, minutos con el tronco en rojo: 60 → apagada"} {
		if !strings.Contains(b, want) {
			t.Errorf("la vista previa no dice %q", want)
		}
	}
	if e.cuenta(t, rows) != 0 {
		t.Fatal("la vista previa cambió algo")
	}

	// Solo lo elegido: con «lo que choca», las cifras de la cola se quedan como estaban y lo demás no se toca.
	e.cpost(t, path, url.Values{"origen": {"otro"}, "que": {"queue_clash"}, "aplicar": {"si"}})
	if e.cuenta(t, rows) != 1 || e.cuenta(t, `SELECT count(*) FROM issue_queue_settings s JOIN projects p ON p.id = s.project_id
		WHERE p.slug = 'jig' AND s.clash_wait AND s.lease_hours = 2 AND s.per_agent = 3`) != 1 {
		t.Fatal("no copió solo qué hacer con lo que choca")
	}

	all.Set("aplicar", "si")
	if w := e.cpost(t, path, all); w.Code != http.StatusOK || !strings.Contains(body(w), "Resultado de copiar") {
		t.Fatalf("aplicar: %d", w.Code)
	}
	if e.cuenta(t, `SELECT count(*) FROM projects p
		JOIN issue_queue_settings q ON q.project_id = p.id
		JOIN agent_question_settings a ON a.project_id = p.id
		JOIN stall_alert_settings s ON s.project_id = p.id
		WHERE p.slug = 'jig' AND q.lease_hours = 4 AND q.per_project = 7 AND q.clash_wait
			AND a.ttl_hours = 24 AND a.per_day_owner = 50 AND s.no_land_minutes = 60 AND s.red_minutes = 0 AND s.repeat_count = 4`) != 1 {
		t.Fatal("no quedaron como en el origen")
	}
	for _, action := range []string{"project.queue.settings", "project.questions.settings", "project.stalls.settings", "project.settings.copied"} {
		if e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = $1`, action) == 0 {
			t.Errorf("sin auditoría de %s", action)
		}
	}
	if b := body(e.cpost(t, path, all)); !strings.Contains(b, "Nada que cambiar") {
		t.Error("repetirlo debía decir que no hay nada que cambiar")
	}

	// Sin los ajustes del destino: ni siquiera la pantalla.
	e.sql(t, `UPDATE issue_queue_settings SET lease_hours = 8 WHERE project_id = (SELECT id FROM projects WHERE slug = 'otro')`)
	e.lectorDeJig(t, e.addUser(t, "leo", "reader", false).ID)
	e.cookie = e.loginAs(t, "leo")
	if w := e.get(t, path); w.Code != http.StatusForbidden {
		t.Errorf("sin los ajustes del destino: %d", w.Code)
	}
	e.cpost(t, path, all)
	if e.cuenta(t, `SELECT count(*) FROM issue_queue_settings WHERE lease_hours = 8`) != 1 {
		t.Fatal("cambió sin los ajustes del destino")
	}

	// Mantiene el destino sin ser de la organización. Del origen privado no sabe nada; con el origen público lo ve, pero sus
	// ajustes del enjambre son de los miembros.
	ctx := context.Background()
	nina := e.addUser(t, "nina", "", false)
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	jig, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: jig.ID, UserID: &nina.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE issue_queue_settings SET lease_hours = 9 WHERE project_id = (SELECT id FROM projects WHERE slug = 'otro')`)
	e.cookie = e.loginAs(t, "nina")
	if b := body(e.get(t, path)); strings.Contains(b, `value="otro"`) {
		t.Error("ofrece un origen que no puede ver")
	}
	if w := e.cpost(t, path, all); w.Code != http.StatusNotFound {
		t.Errorf("origen que no ve: %d", w.Code)
	}
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'otro'`)
	w := e.cpost(t, path, all)
	if b := body(w); w.Code != http.StatusForbidden || strings.Contains(b, "→ 9") {
		t.Errorf("origen del que no es miembro: %d", w.Code)
	}
	if e.cuenta(t, `SELECT count(*) FROM issue_queue_settings WHERE lease_hours = 9`) != 1 {
		t.Fatal("copió sin poder ver el origen")
	}
}
