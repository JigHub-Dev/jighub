package api_test

import (
	"testing"

	"jighub/internal/authz"
)

func TestIssueEstimatesAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectSettings)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	f.maintains(t, f.ana, f.pub) // la escala pide project.settings

	if code, obj, _ := f.send("GET", base+"/issues/estimates", "", ""); code != 200 || obj["scale"] != "" {
		t.Fatalf("apagadas de fábrica: %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", base+"/issues", maint, `{"title":"Antes","estimate":"3"}`); code != 422 {
		t.Fatalf("estimar apagadas: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/issues/estimates", reader, `{"scale":"points"}`); code != 403 {
		t.Fatalf("escala sin permiso: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/issues/estimates", maint, `{"scale":"horas"}`); code != 422 {
		t.Fatalf("escala rara: %d", code)
	}
	if code, obj, _ := f.send("PUT", base+"/issues/estimates", maint, `{"scale":"sizes"}`); code != 200 || obj["scale"] != "sizes" || len(obj["sizes"].([]any)) != 6 {
		t.Fatalf("encender: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/issues", maint, `{"title":"Con talla","estimate":"M"}`); code != 201 || obj["estimate"] != "M" || obj["estimate_points"] != float64(3) {
		t.Fatalf("abrir con talla: %d %v", code, obj)
	}
	if code, _, _ := f.send("PATCH", base+"/issues/1", reader, `{"estimate":"L"}`); code != 403 {
		t.Fatalf("estimar sin triaje: %d", code)
	}
	if code, _, _ := f.send("PATCH", base+"/issues/1", maint, `{"title":"No debe cambiar","estimate":"4"}`); code != 422 {
		t.Fatalf("talla mala: %d", code)
	}
	if _, obj, _ := f.send("GET", base+"/issues/1", "", ""); obj["title"] != "Con talla" || obj["estimate"] != "M" {
		t.Fatalf("una petición rechazada no cambia nada: %v", obj)
	}
	if code, _, arr := f.send("GET", base+"/issues?q=estimacion:%3E%3DM", "", ""); code != 200 || len(arr) != 1 {
		t.Fatalf("filtrar: %d %v", code, arr)
	}
	if code, obj, _ := f.send("PATCH", base+"/issues/1", maint, `{"estimate":""}`); code != 200 || obj["estimate"] != nil {
		t.Fatalf("quitar: %d %v", code, obj)
	}
}
