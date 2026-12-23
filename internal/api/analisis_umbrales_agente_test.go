package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un agente que mantiene el proyecto endurece lo que pide el análisis, pero no lo apaga ni lo afloja: ni con los ajustes, ni
// descartando lo que cuenta, ni borrando el informe.
func TestAnalisisUmbralesAgente(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	f.withIssues() // la papelera del proyecto
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings}
	admin := f.token(t, f.ana, f.ana, perms...)
	bot := f.token(t, f.bot, f.ana, perms...)
	put := func(tok, body string, want int) {
		t.Helper()
		if code, obj, _ := f.send("PUT", gateBase+"/analysis/settings", tok, body); code != want {
			t.Errorf("%s: %d %v", body, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", gateBase+"/changes/1/analysis/sarif", bot, sarifOne); code != 201 {
		t.Fatalf("enviar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", gateBase+"/changes/1/analysis/coverage?format=lcov", bot, "SF:a/b.go\nDA:1,1\nDA:2,0\nend_of_record\n"); code != 201 {
		t.Fatalf("cobertura: %d %v", code, obj)
	}

	// Endurecer sí.
	put(bot, `{"gate_severity":"high","gate_coverage":40}`, 200)
	put(bot, `{"gate_severity":"medium","gate_coverage":80,"gate_all":true}`, 200)

	// Apagar o aflojar cualquiera, no; y nada cambia.
	strict := `"gate_severity":"medium","gate_coverage":80,"gate_all":true`
	for _, body := range []string{
		`{}`,
		`{"gate_severity":"high","gate_coverage":80,"gate_all":true}`,
		`{"gate_coverage":80,"gate_all":true}`,
		`{"gate_severity":"medium","gate_coverage":79,"gate_all":true}`,
		`{"gate_severity":"medium","gate_all":true}`,
		`{"gate_severity":"medium","gate_coverage":80}`,
		`{` + strict + `,"notify":false}`,
	} {
		put(bot, body, 403)
	}
	if _, obj, _ := f.send("GET", gateBase+"/analysis/settings", bot, ""); obj["gate_severity"] != "medium" || obj["gate_coverage"] != float64(80) || obj["gate_all"] != true || obj["notify"] != true {
		t.Fatalf("cambió algo: %v", obj)
	}
	put(bot, `{"gate_severity":"low","gate_coverage":90,"gate_all":true}`, 200)

	// Lo que cuenta para el umbral no se descarta ni se borra su informe.
	_, _, found := f.send("GET", gateBase+"/analysis/findings?tx=1", bot, "")
	id := found[0].(map[string]any)["id"].(string)
	if code, obj, _ := f.send("POST", gateBase+"/analysis/findings/"+id+"/dismiss", bot, `{"reason":"estorba"}`); code != 403 {
		t.Errorf("descartar: %d %v", code, obj)
	}
	_, _, reports := f.send("GET", gateBase+"/analysis/reports?tx=1", bot, "")
	if len(reports) != 2 {
		t.Fatalf("informes: %v", reports)
	}
	for _, x := range reports {
		id := x.(map[string]any)["id"].(string)
		if code, obj, _ := f.send("DELETE", gateBase+"/analysis/reports/"+id, bot, ""); code != 403 {
			t.Errorf("borrar: %d %v", code, obj)
		}
	}
	if f.analysisRows(t, "analysis_report") != 2 || f.analysisRows(t, "analysis_dismissal") != 0 {
		t.Fatal("un rechazo cambió algo")
	}

	// La persona sí, y sin umbral el agente vuelve a descartar y borrar.
	put(admin, `{}`, 200)
	if code, obj, _ := f.send("POST", gateBase+"/analysis/findings/"+id+"/dismiss", bot, `{"reason":"no aplica"}`); code != 204 {
		t.Errorf("descartar sin umbral: %d %v", code, obj)
	}
	before := f.analysisRows(t, "analysis_finding") + f.analysisRows(t, "analysis_coverage")
	for _, x := range reports {
		if code, obj, _ := f.send("DELETE", gateBase+"/analysis/reports/"+x.(map[string]any)["id"].(string), bot, ""); code != 204 {
			t.Errorf("borrar sin umbral: %d %v", code, obj)
		}
	}

	// Lo que borra el agente está en la papelera y vuelve entero; eliminarlo es de personas.
	_, obj, _ := f.send("GET", gateBase+"/removed", bot, "")
	removed, _ := obj["data"].([]any)
	if len(removed) != 2 || f.analysisRows(t, "analysis_report") != 0 {
		t.Fatalf("papelera: %v", obj)
	}
	entry := func(i int) string { return gateBase + "/removed/" + removed[i].(map[string]any)["id"].(string) }
	if code, obj, _ := f.send("DELETE", entry(0), bot, ""); code != 403 {
		t.Errorf("eliminar: %d %v", code, obj)
	}
	for i := range removed {
		if code, obj, _ := f.send("POST", entry(i)+"/restore", bot, "{}"); code != 200 {
			t.Errorf("restaurar: %d %v", code, obj)
		}
	}
	if after := f.analysisRows(t, "analysis_finding") + f.analysisRows(t, "analysis_coverage"); f.analysisRows(t, "analysis_report") != 2 || after != before {
		t.Errorf("volvieron %d filas de %d", after, before)
	}
}
