package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/store"
)

func TestResumenDelDiaPorAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for _, p := range []store.Project{f.pub, f.priv} {
		if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Kind: "land", Agent: "claude-ana", Motive: "m", Folder: "f",
			LandedAt: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}}); err != nil {
			t.Fatal(err)
		}
		if err := autoria.Registrar(ctx, f.q, p.ID, 1, f.bot.ID, f.ana.ID); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/user/today"
	if code, _, _, _ := f.get(path, ""); code != 401 {
		t.Errorf("sin token: %d", code)
	}
	code, got, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead))
	if code != 200 || got["changes"] != float64(2) || got["email_frequency"] != "nunca" {
		t.Fatalf("ana: %d %v", code, got)
	}
	// beto no lee el privado ni es responsable del agente: no cuenta nada.
	code, got, _, _ = f.get(path, f.token(t, f.beto, f.beto, authz.UserRead, authz.ProjectRead))
	if code != 200 || got["changes"] != float64(0) {
		t.Fatalf("beto: %d %v", code, got)
	}
	// La frecuencia del correo: pide user.notifications, no se enciende sin correo saliente y no es de agentes.
	const mail = path + "/email"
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
	if _, got, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead)); got["email_frequency"] != "semana" {
		t.Errorf("tras guardar: %v", got)
	}
	if code, _, _ := f.send("PUT", mail, f.token(t, f.bot, f.ana, authz.UserNotifications), `{"frequency":"dia"}`); code != 403 {
		t.Errorf("agente: %d", code)
	}
	// Un agente no tiene resumen.
	if code, _, _, _ := f.get(path, f.token(t, f.bot, f.ana, authz.ProjectRead)); code != 403 {
		t.Errorf("agente: %d", code)
	}
}

// La ventana y el agente: lo que queda fuera de las horas pedidas o es de otro agente no cuenta.
func TestResumenDelDiaPorHorasYAgente(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: f.priv.ID, Tx: 1, Kind: "land", Agent: "claude-ana", Motive: "m", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now().Add(-3 * time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := autoria.Registrar(ctx, f.q, f.priv.ID, 1, f.bot.ID, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	token := f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead)
	for query, want := range map[string]float64{"": 1, "?hours=2": 0, "?hours=8&agent=@claude-ana": 1, "?agent=otro": 0} {
		code, got, _, _ := f.get("/api/v1/user/today"+query, token)
		if code != 200 || got["changes"] != want {
			t.Errorf("%q: %d %v", query, code, got)
		}
	}
	for _, query := range []string{"?hours=0", "?hours=169", "?hours=x"} {
		if code, _, _, _ := f.get("/api/v1/user/today"+query, token); code != 422 {
			t.Errorf("%q: %d", query, code)
		}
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
