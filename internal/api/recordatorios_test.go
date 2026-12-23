package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// El recordatorio es de cada persona; el que pone un agente es para su responsable.
func TestRecordatorio(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead)
	const issues = "/api/v1/projects/acme/abierto/issues"
	const route = issues + "/1/reminder"
	if code, o, _ := f.send("POST", issues, ana, `{"title":"Uno","body":"descripción"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", route, bot, `{"when":"luego"}`); code != 422 {
		t.Fatalf("hora rara: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", route, bot, `{"when":"semana"}`); code != 200 || o["at"] == nil {
		t.Fatalf("poner: %d %v", code, o)
	}
	if code, o, _ := f.send("GET", route, ana, ""); code != 200 || o["at"] == nil {
		t.Fatalf("es de la responsable: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", route, ana, ""); code != 204 {
		t.Fatalf("quitar: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", route, ana, ""); code != 404 {
		t.Fatalf("ya no está: %d %v", code, o)
	}
}
