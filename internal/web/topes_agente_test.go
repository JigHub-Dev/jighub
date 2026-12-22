package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/topesagente"
)

func TestAgentLimitsStopWarnAndResume(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), http.StatusSeeOther)
	robot, err := e.q.GetUserByHandle(ctx, "robot")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/ajustes/agentes/robot/topes", url.Values{"por_hora": {"2"}, "archivos": {"5"}}), http.StatusSeeOther)
	expect(t, e.get(t, "/ajustes/agentes/robot"), http.StatusOK, "Topes", "0 de 2 cambios", "Qué solo se avisa")

	svc := &topesagente.Service{Q: e.q}
	land := func(tx int64, files int32, at time.Time) {
		t.Helper()
		if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "robot",
			Motive: "m", Task: "t", Folder: "f", Files: files, LandedAt: pgtype.Timestamptz{Time: at, Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	veto := func(at time.Time) bool {
		t.Helper()
		v, err := svc.Freno()(ctx, authz.ActorOf(robot), p, at)
		if err != nil {
			t.Fatal(err)
		}
		return v != nil
	}

	// Por la hora: con el segundo cambio ya no cabe otro, y vuelve solo.
	now := time.Now()
	land(1001, 1, now)
	if veto(now.Add(5 * time.Second)) {
		t.Fatal("un cambio de dos no para")
	}
	land(1002, 1, now)
	if !veto(now.Add(10 * time.Second)) {
		t.Fatal("dos cambios de dos tienen que parar")
	}
	if veto(now.Add(time.Hour + time.Minute)) {
		t.Fatal("pasada la hora vuelve solo")
	}

	// Por archivos: queda parado también pasada la hora, hasta que lo reanudan.
	land(1003, 9, now)
	if !veto(now.Add(2 * time.Hour)) {
		t.Fatal("un cambio de 9 archivos con tope 5 lo deja parado")
	}
	expect(t, e.get(t, "/ajustes/agentes/robot"), http.StatusOK, "parado", "@1003", "Reanudar")
	expect(t, e.cpost(t, "/ajustes/agentes/robot/topes/reanudar", url.Values{}), http.StatusSeeOther)
	if veto(now.Add(3 * time.Hour)) {
		t.Fatal("reanudado no sigue parado")
	}

	// Un número fuera de rango no cambia nada; los dos vacíos quitan los topes.
	expect(t, e.cpost(t, "/ajustes/agentes/robot/topes", url.Values{"por_hora": {"-1"}}), http.StatusSeeOther)
	if row, err := e.q.AgentLimitsGet(ctx, robot.ID); err != nil || row.PerHour == nil || *row.PerHour != 2 {
		t.Fatalf("un número malo no cambia los topes: %+v (%v)", row, err)
	}
	expect(t, e.cpost(t, "/ajustes/agentes/robot/topes", url.Values{"por_hora": {""}, "archivos": {""}}), http.StatusSeeOther)
	if _, err := e.q.AgentLimitsGet(ctx, robot.ID); err == nil {
		t.Fatal("los topes siguen")
	}
}

// El agente lee sus topes con su token y no hay ninguna ruta de API que los cambie.
func TestAgentLimitsAreReadOnlyForTheAgent(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), http.StatusSeeOther)
	expect(t, e.cpost(t, "/ajustes/agentes/robot/topes", url.Values{"por_hora": {"3"}}), http.StatusSeeOther)
	page := expect(t, e.cpost(t, "/ajustes/agentes/robot/tokens", url.Values{"nombre": {"bot"}, "dias": {"7"}, "permiso": {"project.read"}, "alcance": {"todos"}}), http.StatusOK)
	token := tokenRe.FindString(page)
	code, out := e.api(t, "/api/v1/user/limits", token)
	if code != http.StatusOK || out["per_hour"] != float64(3) || out["stopped"] != false {
		t.Fatalf("topes propios: %d %v", code, out)
	}
	e.cookie = nil
	if w := e.cpost(t, "/ajustes/agentes/robot/topes", url.Values{"por_hora": {""}}); w.Code == http.StatusOK {
		t.Fatal("sin sesión no se cambian")
	}
	if code, out := e.api(t, "/api/v1/user/limits", token); code != http.StatusOK || out["per_hour"] != float64(3) {
		t.Fatalf("cambiaron sin sesión: %d %v", code, out)
	}
}
