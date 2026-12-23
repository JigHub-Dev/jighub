package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// El lote descarta todos o ninguno, cada descarte guarda su categoría y reabrir la quita.
func TestDescartarAnalisisEnLote(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	if code, obj, _ := f.send("POST", gateBase+"/changes/1/analysis/sarif", admin, sarifOne); code != 201 {
		t.Fatalf("enviar: %d %v", code, obj)
	}
	_, _, found := f.send("GET", gateBase+"/analysis/findings?tx=1", admin, "")
	id := found[0].(map[string]any)["id"].(string)
	url := gateBase + "/analysis/findings/dismiss"
	for body, want := range map[string]int{
		`{"ids":[],"reason":"x"}`:                                                    422,
		`{"ids":["` + id + `"],"reason":" "}`:                                        422,
		`{"ids":["` + id + `"],"reason":"x","cause":"porque sí"}`:                    422,
		`{"ids":["` + id + `","00000000-0000-0000-0000-000000000001"],"reason":"x"}`: 404,
	} {
		if code, obj, _ := f.send("POST", url, admin, body); code != want {
			t.Errorf("%s: %d %v", body, code, obj)
		}
	}
	if f.analysisRows(t, "analysis_dismissal") != 0 || f.analysisRows(t, "analysis_dismissal_cause") != 0 {
		t.Fatal("un rechazo descartó algo")
	}
	code, obj, _ := f.send("POST", url, admin, `{"ids":["`+id+`","`+id+`"],"reason":"es de una prueba","cause":"used_in_tests"}`)
	if code != 200 || obj["dismissed"] != float64(1) {
		t.Fatalf("lote: %d %v", code, obj)
	}
	_, _, found = f.send("GET", gateBase+"/analysis/findings?tx=1&state=dismissed", admin, "")
	if len(found) != 1 || found[0].(map[string]any)["dismissed"].(map[string]any)["cause"] != "used_in_tests" {
		t.Fatalf("categoría: %v", found)
	}
	if code, _, _ := f.send("POST", url, admin, `{"ids":["`+id+`"],"reason":"otra vez"}`); code != 409 {
		t.Errorf("ya estaba: %d", code)
	}
	if code, obj, _ := f.send("POST", gateBase+"/analysis/findings/"+id+"/reopen", admin, ""); code != 204 {
		t.Fatalf("reabrir: %d %v", code, obj)
	}
	if f.analysisRows(t, "analysis_dismissal_cause") != 0 {
		t.Error("reabrir deja la categoría")
	}
}
