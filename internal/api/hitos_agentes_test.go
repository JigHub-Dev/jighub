package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Un agente lleva hitos y etiquetas, también borrar, con lo que puede quien responde por él, y queda en la auditoría quién
// hizo cada cambio. Fusionar no tiene vuelta: lo hace una persona.
func TestAgenteConHitosYEtiquetas(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.withIssues()
	f.botEnCerrado(t, "maintainer")
	base := "/api/v1/projects/acme/cerrado"
	perms := []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings, authz.ProjectComment, authz.UserRead}
	bot := f.token(t, f.bot, f.ana, perms...)
	lector := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead)
	ajeno := f.otroAgente(t)

	code, m, _ := f.send("POST", base+"/milestones", bot, `{"title":"v1"}`)
	if code != 201 {
		t.Fatalf("crear hito: %d %v", code, m)
	}
	hito := base + "/milestones/" + m["id"].(string)
	for _, n := range []string{"uno", "dos"} {
		if code, obj, _ := f.send("POST", base+"/issues", bot, `{"title":"`+n+`"}`); code != 201 {
			t.Fatalf("abrir: %d %v", code, obj)
		}
	}
	for _, path := range []string{"/issues/1", "/issues/2"} {
		if code, obj, _ := f.send("PATCH", base+path, bot, `{"milestone":"v1"}`); code != 200 {
			t.Fatalf("poner hito: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("PUT", hito+"/issues/2/position", bot, `{"move":"first"}`); code != 200 || obj["position"] != float64(1) {
		t.Fatalf("ordenar: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", hito+"/issues/2/position", lector, `{"move":"last"}`); code != 403 {
		t.Fatalf("ordenar sin project.land: %d", code)
	}
	if code, _, _ := f.send("PUT", hito+"/issues/2/position", ajeno, `{"move":"last"}`); code != 404 {
		t.Fatalf("ordenar siendo de otro dueño: %d", code)
	}
	for _, tok := range []string{lector, ajeno} {
		if code, _, _ := f.send("PATCH", hito, tok, `{"state":"closed"}`); code != 403 && code != 404 {
			t.Fatalf("cerrar sin permiso: %d", code)
		}
		if code, _, _ := f.send("POST", base+"/labels", tok, `{"name":"x","color":"ff0000"}`); code != 403 && code != 404 {
			t.Fatalf("etiqueta sin permiso: %d", code)
		}
	}
	if code, obj, _ := f.send("PATCH", hito, bot, `{"state":"closed"}`); code != 200 || obj["state"] != "closed" {
		t.Fatalf("cerrar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/labels", bot, `{"name":"fallo","color":"ff0000"}`); code != 201 {
		t.Fatalf("crear etiqueta: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/labels", bot, `{"name":"defecto","color":"00ff00"}`); code != 201 {
		t.Fatalf("crear la de destino: %d %v", code, obj)
	}
	const merge, body = "/labels/fallo/merge", `{"into":"defecto","confirm_uses":0}`
	for _, tok := range []string{lector, ajeno} {
		for _, req := range [][3]string{{"DELETE", hito, ""}, {"DELETE", base + "/labels/fallo", ""}, {"POST", base + merge, body}} {
			if code, _, _ := f.send(req[0], req[1], tok, req[2]); code != 403 && code != 404 {
				t.Fatalf("%s %s sin permiso: %d", req[0], req[1], code)
			}
		}
	}
	for _, in := range []string{`{"into":"defecto"}`, body} {
		if code, obj, _ := f.send("POST", base+merge, bot, in); code != 403 || errCode(obj) != "people_only" {
			t.Fatalf("un agente fusiona: %d %v", code, obj)
		}
	}
	persona := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, obj, _ := f.send("POST", base+merge, persona, body); code != 200 {
		t.Fatalf("la persona fusiona: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", base+"/labels/defecto", bot, ""); code != 204 {
		t.Fatalf("el agente borra la etiqueta: %d", code)
	}
	if code, _, _ := f.send("DELETE", hito, bot, ""); code != 204 {
		t.Fatalf("el agente borra el hito: %d", code)
	}
	for _, action := range []string{"milestone.created", "milestone.reordered", "milestone.changed", "label.created", "milestone.deleted", "label.deleted"} {
		var n int
		err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = $1 AND actor_id = $2 AND actor_kind = 'agent'`, action, f.bot.ID).Scan(&n)
		want := 1
		if action == "label.created" {
			want = 2
		}
		if err != nil || n != want {
			t.Errorf("auditoría de %s con el agente: %d %v", action, n, err)
		}
	}
}

func TestJhHitosYEtiquetas(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.withIssues()
	f.botEnCerrado(t, "maintainer")
	url := f.servidor(t)
	jh := jhDe(t, url, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings, authz.UserRead))
	const p = "acme/cerrado"
	for _, args := range [][]string{
		{"hito", "crear", p, "--titulo", "v1", "--fecha", "2027-01-31"},
		{"hito", "editar", p, "v1", "--texto", "lo primero", "--fecha", ""},
		{"hito", "cerrar", p, "V1"},
		{"hito", "reabrir", p, "v1"},
		{"hito", "ver", p, "v1"},
		{"hitos", p},
		{"etiqueta", "crear", p, "fallo", "--color", "ff0000"},
		{"etiqueta", "editar", p, "fallo", "--descripcion", "algo va mal"},
		{"etiquetas", p},
		{"etiqueta", "de-la-organizacion", p},
	} {
		if code, out := jh(args...); code != 0 {
			t.Fatalf("jh %s: %d %s", strings.Join(args, " "), code, out)
		}
	}
	for _, args := range [][]string{{"etiqueta", "fusionar", p, "fallo", "bug"}, {"etiqueta", "fusionar", p, "fallo", "bug", "--usos", "0"}} {
		if code, out := jh(args...); code == 0 {
			t.Fatalf("jh %s con un agente: %s", strings.Join(args, " "), out)
		}
	}
	lector := jhDe(t, url, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	ajeno := jhDe(t, url, f.otroAgente(t))
	for _, run := range []func(...string) (int, string){lector, ajeno} {
		if code, out := run("hito", "cerrar", p, "v1"); code == 0 {
			t.Fatalf("cerrar sin permiso: %s", out)
		}
		if code, out := run("etiqueta", "crear", p, "x", "--color", "ff0000"); code == 0 {
			t.Fatalf("crear sin permiso: %s", out)
		}
	}
}
