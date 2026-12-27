package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// El correo del resumen pide user.notifications, no se enciende sin correo saliente y no es de agentes.
func TestEncenderElResumenPorAPI(t *testing.T) {
	f := setup(t)
	const mail = "/api/v1/user/today/email"
	mark := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications)
	if code, _, _ := f.send("PUT", mail, mark, `{"frequency":"semana"}`); code != 409 {
		t.Errorf("sin correo saliente: %d", code)
	}
	f.a.SetMail(true)
	if code, _, _ := f.send("PUT", mail, f.token(t, f.ana, f.ana, authz.UserRead), `{"frequency":"semana"}`); code != 403 {
		t.Errorf("sin user.notifications: %d", code)
	}
	if code, _, _ := f.send("PUT", mail, mark, `{"frequency":"mes"}`); code != 422 {
		t.Errorf("frecuencia rara: %d", code)
	}
	if code, set, _ := f.send("PUT", mail, mark, `{"frequency":"semana"}`); code != 200 || set["frequency"] != "semana" {
		t.Fatalf("semanal: %d %v", code, set)
	}
	if code, _, _ := f.send("PUT", mail, f.token(t, f.bot, f.ana, authz.UserNotifications), `{"frequency":"dia"}`); code != 403 {
		t.Errorf("agente: %d", code)
	}
}

// La suscripción al correo: la hora, la zona y los proyectos se leen y se cambian; un agente la lee y no la cambia, y nadie
// elige un proyecto del que no es miembro.
func TestSuscripcionDelResumenPorAPI(t *testing.T) {
	f := setup(t)
	f.a.SetMail(true)
	const path = "/api/v1/user/today/email"
	read := f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead)
	mark := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications, authz.ProjectRead)
	code, got, _, _ := f.get(path, read)
	if code != 200 || got["frequency"] != "nunca" || got["hour"] != float64(12) || got["timezone"] != "UTC" || got["all_projects"] != true {
		t.Fatalf("por omisión: %d %v", code, got)
	}
	for body, want := range map[string]int{
		`{}`:                              422,
		`{"hour":24}`:                     422,
		`{"timezone":"Marte/Olimpo"}`:     422,
		`{"timezone":"Local"}`:            422,
		`{"projects":["acme/no-existe"]}`: 422,
		`{"projects":["sin-barra"]}`:      422,
	} {
		if code, out, _ := f.send("PUT", path, mark, body); code != want {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	code, set, _ := f.send("PUT", path, mark, `{"frequency":"dia","hour":7,"timezone":"America/Bogota","projects":["acme/cerrado","acme/abierto"]}`)
	if code != 200 || set["hour"] != float64(7) || set["timezone"] != "America/Bogota" || set["all_projects"] != false || len(set["projects"].([]any)) != 2 {
		t.Fatalf("guardar: %d %v", code, set)
	}
	// Lo que no va se queda como está.
	if code, set, _ := f.send("PUT", path, mark, `{"hour":9}`); code != 200 || set["frequency"] != "dia" || set["timezone"] != "America/Bogota" || len(set["projects"].([]any)) != 2 {
		t.Fatalf("solo la hora: %d %v", code, set)
	}
	// El agente lee la de quien responde por él y no la cambia, ni con el permiso.
	agent := f.token(t, f.bot, f.ana, authz.UserRead, authz.UserNotifications, authz.ProjectRead)
	if code, got, _, _ := f.get(path, agent); code != 200 || got["frequency"] != "dia" || got["hour"] != float64(9) {
		t.Fatalf("agente lee: %d %v", code, got)
	}
	if code, _, _ := f.send("PUT", path, agent, `{"hour":3}`); code != 403 {
		t.Errorf("agente cambia: %d", code)
	}
	// beto no es miembro del privado, y la suya sigue como estaba.
	beto := f.token(t, f.beto, f.beto, authz.UserRead, authz.UserNotifications, authz.ProjectRead)
	if code, _, _ := f.send("PUT", path, beto, `{"projects":["acme/cerrado"]}`); code != 422 {
		t.Errorf("proyecto ajeno: %d", code)
	}
	if _, got, _, _ := f.get(path, beto); got["frequency"] != "nunca" || got["all_projects"] != true {
		t.Errorf("beto: %v", got)
	}
	if code, set, _ := f.send("PUT", path, mark, `{"projects":[]}`); code != 200 || set["all_projects"] != true {
		t.Errorf("todos otra vez: %d %v", code, set)
	}
	if code, _, _, _ := f.get(path, ""); code != 401 {
		t.Errorf("sin token: %d", code)
	}
}
