package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Las listas dicen cómo va cada propuesta y el detalle trae sus versiones.
func TestEstadoEnListasYVersiones(t *testing.T) {
	a := newAutoAPI(t)
	review := func() any {
		t.Helper()
		code, o, _, _ := a.get(autoBase, a.betoTok)
		if code != 200 {
			t.Fatalf("lista: %d %v", code, o)
		}
		data, _ := o["data"].([]any)
		if len(data) != 1 {
			t.Fatalf("lista: %v", o)
		}
		return data[0].(map[string]any)["review"]
	}
	if got := review(); got != nil {
		t.Fatalf("sin veredictos no hay marca: %v", got)
	}
	// Revisar pide project.comment, que el token de unir no lleva.
	reviewTok := a.token(t, a.diego, a.diego, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if code, o, _ := a.send("POST", autoBase+"/1/verdicts", reviewTok, `{"version":1,"verdict":"request_changes","body":"falta un ejemplo"}`); code >= 300 {
		t.Fatalf("pedir cambios: %d %v", code, o)
	}
	if got := review(); got != "request_changes" {
		t.Fatalf("con cambios pedidos: %v", got)
	}
	code, o, _, _ := a.get(autoBase+"/1", a.betoTok)
	if code != 200 {
		t.Fatalf("detalle: %d %v", code, o)
	}
	versions, _ := o["versions"].([]any)
	if len(versions) != 1 || versions[0].(map[string]any)["version"] != float64(1) {
		t.Fatalf("versiones: %v", o["versions"])
	}
}
