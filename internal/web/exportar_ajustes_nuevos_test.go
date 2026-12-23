package web_test

import (
	"encoding/json"
	"testing"
)

// ajustes.json lleva lo que se configura en la participación, las propuestas y los agentes, y nada de quien lo puso.
func TestExportarLosAjustesDeParticipacionYAgentes(t *testing.T) {
	e := exportEnv(t)
	ana := mustUser(t, e, "ana")
	e.sql(t, `INSERT INTO project_interaction (project_id, open_issues_max, claims_enabled, claims_days, claims_max, updated_by)
		SELECT id, 4, true, 9, 3, $1 FROM projects WHERE slug = 'jig'`, ana.ID)
	e.sql(t, `INSERT INTO interaction_limits (project_id, kind, reason, created_by, expires_at)
		SELECT id, 'miembros', 'ola de ruido', $1, now() + interval '1 day' FROM projects WHERE slug = 'jig'`, ana.ID)
	e.sql(t, `INSERT INTO first_contribution_holds (project_id, enabled_by) SELECT id, $1 FROM projects WHERE slug = 'jig'`, ana.ID)
	e.sql(t, `INSERT INTO proposal_settings (project_id, review_required, review_min, label_rules)
		SELECT id, true, 2, 'docs/** = documentacion' FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO freeze_windows (project_id, starts_at, ends_at, reason, repeat_weekly)
		SELECT id, now(), now() + interval '2 days', 'fin de semana', true FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO issue_queue_settings (project_id, lease_hours, per_agent, per_owner, per_project, max_queued, max_tries)
		SELECT id, 12, 2, 5, 20, 30, 3 FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO agent_question_settings (project_id, ttl_hours, per_agent, per_owner, per_project, per_day_owner)
		SELECT id, 48, 3, 6, 9, 40 FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO task_retention (project_id, run_days, file_days) SELECT id, 120, 30 FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO token_budgets (project_id, period, tokens, since, set_by)
		SELECT id, 'month', 5000000, now(), $1 FROM projects WHERE slug = 'jig'`, ana.ID)

	raw := e.bajarExportacion(t, e.pedirExportacion(t))["ajustes.json"]
	var doc struct {
		Interaccion struct {
			Apartar bool `json:"apartar_tareas"`
			Dias    int  `json:"dias_de_una_tarea_apartada"`
			Tope    int  `json:"tareas_apartadas_por_persona"`
			Issues  int  `json:"issues_abiertos_a_la_vez"`
		} `json:"interaccion"`
		Limite      map[string]any   `json:"limite_de_interaccion"`
		Retiene     bool             `json:"retiene_la_primera_contribucion"`
		Propuestas  map[string]any   `json:"propuestas"`
		Congela     []map[string]any `json:"congelaciones_semanales"`
		Cola        map[string]any   `json:"cola_de_agentes"`
		Preguntas   map[string]any   `json:"preguntas_de_agentes"`
		Retencion   map[string]any   `json:"retencion_de_tareas"`
		Presupuesto []map[string]any `json:"presupuesto_de_tokens"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	if i := doc.Interaccion; !i.Apartar || i.Dias != 9 || i.Tope != 3 || i.Issues != 4 {
		t.Errorf("interaccion: %+v", i)
	}
	if doc.Limite["quien"] != "miembros" || doc.Limite["motivo"] != "ola de ruido" || !doc.Retiene {
		t.Errorf("límite y retención: %v %v", doc.Limite, doc.Retiene)
	}
	if doc.Propuestas["exige_revision"] != true || doc.Propuestas["vistos_buenos_minimos"] != 2.0 || doc.Propuestas["etiquetas_por_ruta"] != "docs/** = documentacion" {
		t.Errorf("propuestas: %v", doc.Propuestas)
	}
	if len(doc.Congela) != 1 || doc.Congela[0]["motivo"] != "fin de semana" {
		t.Errorf("congelaciones: %v", doc.Congela)
	}
	if doc.Cola["horas_de_plazo"] != 12.0 || doc.Preguntas["por_responsable_al_dia"] != 40.0 || doc.Retencion["dias_de_archivos"] != 30.0 {
		t.Errorf("agentes: %v %v %v", doc.Cola, doc.Preguntas, doc.Retencion)
	}
	if len(doc.Presupuesto) != 1 || doc.Presupuesto[0]["tokens"] != 5000000.0 || doc.Presupuesto[0]["agente"] != nil {
		t.Errorf("presupuesto: %v", doc.Presupuesto)
	}
}
