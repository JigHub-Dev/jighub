package api_test

import (
	"testing"

	"jighub/internal/authz"
)

func TestPresentacionDeProyecto(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	f.maintains(t, f.ana, f.pub)
	f.maintains(t, f.bot, f.pub)
	const ruta = "/api/v1/projects/acme/abierto/presentation"
	perms := []authz.Action{authz.ProjectRead, authz.ProjectSettings}
	ana, bot := f.token(t, f.ana, f.ana, perms...), f.token(t, f.bot, f.ana, perms...)

	if code, obj, _ := f.send("PATCH", ruta, bot, `{"topics":["cli"]}`); code != 200 {
		t.Errorf("un agente que mantiene cambia los temas: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", ruta, bot, `{"listed":true}`); code != 403 {
		t.Errorf("sin project.visibility un agente no la saca en la galería: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", "/api/v1/projects/acme/cerrado/presentation", bot, `{"topics":["cli"]}`); code != 404 && code != 403 {
		t.Errorf("un agente no toca un proyecto ajeno: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", ruta, ana, `{"homepage":"javascript:x"}`); code != 422 {
		t.Errorf("dirección mala: %d %v", code, obj)
	}
	code, obj, _ := f.send("PATCH", ruta, ana, `{"topics":["CLI","#go"],"description":"Una herramienta","listed":true}`)
	if code != 200 || obj["listed"] != true || len(obj["topics"].([]any)) != 2 {
		t.Fatalf("ana: %d %v", code, obj)
	}
	code, obj, _, _ = f.get(ruta, "")
	if code != 200 || obj["description"] != "Una herramienta" || obj["homepage"] != "" {
		t.Errorf("se lee sin cuenta en un público: %d %v", code, obj)
	}
}
