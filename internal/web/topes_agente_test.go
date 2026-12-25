package web_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/scope"
	"jighub/internal/store"
	"jighub/internal/tokens"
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

// trunkLog es un jig con su registro (del más nuevo al más viejo) que el índice todavía no leyó.
type trunkLog struct {
	records []jigd.Record
	down    bool
	reads   int
}

func (l *trunkLog) Log(_ context.Context, _ string, from, to uint64, limit int) (jigd.LogResult, error) {
	l.reads++
	if l.down {
		return jigd.LogResult{}, errors.New("jig no contesta")
	}
	var out jigd.LogResult
	for _, r := range l.records {
		out.Tip = max(out.Tip, r.Tx)
		if r.Tx >= from && (to == 0 || r.Tx <= to) && len(out.Records) < limit {
			out.Records = append(out.Records, r)
		}
	}
	return out, nil
}

// Con el índice parado los topes cuentan igual: lo que falta se lee de jig y lo apartado, de su tabla.
func TestAgentLimitsCountWhatTheIndexLacks(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"robot", "libre"} {
		expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {h}, "nombre": {h}}), http.StatusSeeOther)
	}
	robot, _ := e.q.GetUserByHandle(ctx, "robot")
	free, _ := e.q.GetUserByHandle(ctx, "libre")
	expect(t, e.cpost(t, "/ajustes/agentes/robot/topes", url.Values{"por_hora": {"2"}}), http.StatusSeeOther)

	log := &trunkLog{}
	svc := &topesagente.Service{Q: e.q, Jig: log}
	now := time.Now()
	land := func(tx uint64) {
		log.records = append([]jigd.Record{{Tx: tx, Agent: "robot", Kind: jigd.Kind{Type: "land"}, Files: 1, TimeUnixMs: now.UnixMilli()}}, log.records...)
	}
	veto := func(u store.User) string {
		t.Helper()
		svc.Forget(u.ID)
		v, err := svc.Freno()(ctx, authz.ActorOf(u), p, now.Add(5*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if v == nil {
			return ""
		}
		return v.Motivo
	}
	// El token firmado apunta dónde puede entrar; nada de esto pasa por el índice.
	if err := svc.Signed(ctx, tokens.Claims{Kind: "agent", Sub: "robot", UID: robot.ID.String(), Scope: scope.Project(p.JigdProject, scope.Land)}); err != nil {
		t.Fatal(err)
	}
	land(2001)
	if why := veto(robot); why != "" {
		t.Fatal("un cambio de dos no para: " + why)
	}

	// Sitio para uno: dos a la vez no pasan los dos.
	release, why, err := svc.Hold(ctx, robot.ID, "robot", p.JigdProject)
	if err != nil || why != "" {
		t.Fatalf("el primero cabe: %q %v", why, err)
	}
	if _, why, err := svc.Hold(ctx, robot.ID, "robot", p.JigdProject); err != nil || why == "" {
		t.Fatalf("el segundo no cabe mientras entra el primero: %v", err)
	}
	release()
	if release, why, err = svc.Hold(ctx, robot.ID, "robot", p.JigdProject); err != nil || why != "" {
		t.Fatalf("si el primero no entró, cabe: %q %v", why, err)
	}
	land(2002)
	release()
	if why := veto(robot); !strings.Contains(why, "tope de 2 cambios") {
		t.Fatal("dos cambios sin indexar tienen que parar: " + why)
	}

	// Sin poder contar, se frena solo a quien tiene tope.
	log.down = true
	if why := veto(robot); why != topesagente.MsgNoCount {
		t.Fatal("sin cuenta: " + why)
	}
	if why := veto(free); why != "" {
		t.Fatal("sin tope no se frena: " + why)
	}

	// Lo apartado del índice también cuenta, aunque jig ya no tenga nada pendiente.
	log.down, log.records = false, nil
	for tx := int64(3001); tx <= 3002; tx++ {
		if err := e.q.AddUnindexedLand(ctx, store.AddUnindexedLandParams{ProjectID: p.ID, Tx: tx, Agent: "robot", Files: 1,
			LandedAt: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	if why := veto(robot); !strings.Contains(why, "tope de 2 cambios") {
		t.Fatal("dos apartados tienen que parar: " + why)
	}
}

// Con el índice al día no se pregunta a jig por cada proyecto en el que el agente puede entrar; al apartar sitio (Hold), sí.
func TestAgentLimitsDoNotAskJigWhatTheIndexKnows(t *testing.T) {
	const projects = 50
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}}), http.StatusSeeOther)
	robot, err := e.q.GetUserByHandle(ctx, "robot")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/ajustes/agentes/robot/topes", url.Values{"por_hora": {"2"}}), http.StatusSeeOther)
	var last store.Project
	var scopes []string
	for i := range projects {
		name := fmt.Sprintf("muchos-%d", i)
		if last, err = e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: name, Name: name, JigdProject: name, Visibility: authz.VisPrivate}); err != nil {
			t.Fatal(err)
		}
		scopes = append(scopes, scope.Project(name, scope.Land))
	}
	now := time.Now()
	log := &trunkLog{}
	behind := map[uuid.UUID]bool{} // los proyectos cuyo índice no está al día
	svc := &topesagente.Service{Q: e.q, Jig: log, IndexCurrent: func(p uuid.UUID) bool { return !behind[p] }}
	if err := svc.Signed(ctx, tokens.Claims{Kind: "agent", Sub: "robot", UID: robot.ID.String(), Scope: strings.Join(scopes, " ")}); err != nil {
		t.Fatal(err)
	}
	state := func() topesagente.State {
		t.Helper()
		svc.Forget(robot.ID)
		log.reads = 0
		st, err := svc.State(ctx, robot.ID, "robot", now.Add(time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if state(); log.reads != 0 {
		t.Fatalf("con el índice al día, %d lecturas a jig", log.reads)
	}
	// En el que va atrasado se sigue contando lo que solo sabe jig.
	log.records = []jigd.Record{{Tx: 1, Agent: "robot", Kind: jigd.Kind{Type: "land"}, Files: 1, TimeUnixMs: now.UnixMilli()}}
	behind[last.ID] = true
	if st := state(); st.LastHour != 1 || log.reads != 2 { // su punta y lo que le falta
		t.Fatalf("con uno atrasado: %d cambios, %d lecturas", st.LastHour, log.reads)
	}
	behind, log.records, log.reads = nil, nil, 0
	release, why, err := svc.Hold(ctx, robot.ID, "robot", last.JigdProject)
	if err != nil || why != "" {
		t.Fatalf("cabe: %q %v", why, err)
	}
	release()
	if log.reads != projects {
		t.Fatalf("al apartar sitio se miran todos en jig: %d lecturas", log.reads)
	}
}
