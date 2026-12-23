package api_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/deployments"
	"jighub/internal/store"
	"jighub/internal/tope"
)

func (f *fixture) withDeployments(t *testing.T) *deployments.Service {
	t.Helper()
	svc := deployments.New(f.q, f.pool, authz.New(f.q), audit.New(f.q))
	f.a.SetDeployments(api.DeploymentTools{
		Deployments: svc,
		Tip:         func(context.Context, store.Project) (uint64, error) { return 5, nil },
		Refresh:     func(context.Context, store.Project, uint64) bool { return true },
	})
	return svc
}

func (f *fixture) person(t *testing.T, handle, orgRole string) store.User {
	t.Helper()
	ctx := context.Background()
	u, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	if orgRole != "" {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: orgRole}); err != nil {
			t.Fatal(err)
		}
	}
	return u
}

func (f *fixture) projectRole(t *testing.T, p store.Project, u store.User, role string) {
	t.Helper()
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: p.ID, UserID: &u.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
}

func whoOf(u store.User) deployments.Who { return deployments.Who{Actor: authz.ActorOf(u)} }

func wantKind(t *testing.T, what string, err error, kind deployments.Kind, code string) {
	t.Helper()
	var e *deployments.Error
	if !errors.As(err, &e) || e.Kind != kind || (code != "" && e.Code != code) {
		t.Fatalf("%s: se esperaba %d %s y llegó %v", what, kind, code, err)
	}
}

func TestDeploymentsAPI(t *testing.T) {
	f := setup(t)
	svc := f.withDeployments(t)
	ctx := context.Background()
	f.seedTrunk(t, f.pub, 5)
	carla := f.person(t, "carla", "maintainer")
	eva := f.person(t, "eva", "") // con cuenta, de ninguna parte
	f.projectRole(t, f.pub, f.ana, "maintainer")
	f.projectRole(t, f.pub, carla, "maintainer")
	f.projectRole(t, f.pub, f.bot, "contributor")
	for _, in := range []deployments.EnvironmentInput{{Name: "pruebas", Position: 1}, {Name: "produccion", Position: 2, NeedsApproval: true, URL: "https://app.example.com"}} {
		if _, created, err := svc.SaveEnvironment(ctx, f.pub, whoOf(f.ana), in); err != nil || !created {
			t.Fatal(created, err)
		}
	}
	base := "/api/v1/projects/acme/abierto"
	rd := f.token(t, f.ana, f.ana, authz.ProjectRead)
	land := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	dep := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectDeploy)
	botDep := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectDeploy)
	anaOK := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectApprove)
	carlaOK := f.token(t, carla, carla, authz.ProjectRead, authz.ProjectApprove)
	body := func(env string, tx int) string { return `{"environment":"` + env + `","tx":` + strconv.Itoa(tx) + `}` }

	// Ver es de quienes forman el proyecto, también en uno público.
	if code, _, _ := f.send("GET", base+"/environments", "", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _ := f.send("GET", base+"/environments", f.token(t, eva, eva, authz.ProjectRead), ""); code != 403 {
		t.Fatalf("de fuera: %d %v", code, obj)
	}
	// Apuntar pide project.deploy: ni leer ni hacer land bastan.
	for _, tok := range []string{rd, land} {
		if code, obj, _ := f.send("POST", base+"/deployments", tok, body("pruebas", 3)); code != 403 {
			t.Fatalf("sin project.deploy: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("POST", base+"/deployments", dep, body("pruebas", 9)); code != 422 {
		t.Fatalf("@N que no está: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/deployments", dep, body("otro", 3)); code != 404 {
		t.Fatalf("entorno que no está: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", base+"/deployments", dep, body("pruebas", 3))
	if code != 201 || obj["state"] != "autorizado" || obj["requested_by"] != "ana" {
		t.Fatalf("apuntar: %d %v", code, obj)
	}
	url := base + "/deployments/" + obj["id"].(string)
	for _, step := range []struct {
		state string
		code  int
	}{{"en_curso", 200}, {"correcto", 200}, {"correcto", 409}, {"cancelado", 409}, {"autorizado", 422}} {
		if code, obj, _ := f.send("POST", url+"/status", dep, `{"state":"`+step.state+`"}`); code != step.code {
			t.Fatalf("%s: %d %v", step.state, code, obj)
		}
	}
	if code, obj, _ := f.send("GET", url, rd, ""); code != 200 || len(obj["events"].([]any)) != 3 {
		t.Fatalf("eventos: %d %v", code, obj)
	}

	// Con visto bueno: ni el guion empieza, ni lo aprueba quien lo pidió, ni un agente.
	code, obj, _ = f.send("POST", base+"/deployments", botDep, body("produccion", 3))
	if code != 201 || obj["state"] != "pedido" || obj["agent"] != true {
		t.Fatalf("pedido del agente: %d %v", code, obj)
	}
	url = base + "/deployments/" + obj["id"].(string)
	if code, obj, _ := f.send("POST", url+"/status", botDep, `{"state":"en_curso"}`); code != 409 {
		t.Fatalf("sin visto bueno: %d %v", code, obj)
	}
	// Por la API no decide ningún token, ni el personal ni el de un agente: se hace en la web.
	for name, tok := range map[string]string{"agente": botDep, "quien lo pidió": anaOK, "otra persona": carlaOK} {
		for _, what := range []string{"/approve", "/reject"} {
			if code, obj, _ := f.send("POST", url+what, tok, ""); code != 403 || errCode(obj) != "approve_on_web" {
				t.Fatalf("%s %s: %d %v", name, what, code, obj)
			}
		}
	}
	id := uuid.MustParse(obj["id"].(string))
	_, err := svc.Decide(ctx, f.pub, whoOf(f.ana), id, true, "", 0)
	wantKind(t, "lo de su agente", err, deployments.KindForbidden, "own_change")
	// Con su sesión, como en la web, otra persona sí.
	if d, err := svc.Decide(ctx, f.pub, whoOf(carla), id, true, "", 0); err != nil || d.State != deployments.StateAuthorized || d.DecidedBy != "carla" {
		t.Fatalf("visto bueno: %+v %v", d, err)
	}

	// Lo que hay en cada sitio, y el historial.
	code, obj, _ = f.send("GET", base+"/environments", rd, "")
	if code != 200 {
		t.Fatalf("entornos: %d %v", code, obj)
	}
	first := obj["data"].([]any)[0].(map[string]any)
	if first["name"] != "pruebas" || first["behind_tip"] != float64(2) {
		t.Fatalf("pruebas: %v", first)
	}
	if code, obj, _ := f.send("GET", base+"/deployments?limit=1", rd, ""); code != 200 || len(obj["data"].([]any)) != 1 || obj["next_cursor"] == nil {
		t.Fatalf("historial: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/deployments?environment=pruebas", rd, ""); code != 200 || len(obj["data"].([]any)) != 1 {
		t.Fatalf("historial de un entorno: %d %v", code, obj)
	}
}

func TestDeploymentsRules(t *testing.T) {
	f := setup(t)
	svc := f.withDeployments(t)
	ctx := context.Background()
	f.seedTrunk(t, f.pub, 5)
	f.projectRole(t, f.pub, f.ana, "maintainer")
	f.projectRole(t, f.pub, f.bot, "contributor")
	ana, beto, bot := whoOf(f.ana), whoOf(f.beto), whoOf(f.bot)

	_, _, err := svc.SaveEnvironment(ctx, f.pub, beto, deployments.EnvironmentInput{Name: "pruebas"})
	wantKind(t, "configurar sin permiso", err, deployments.KindForbidden, "")
	for _, bad := range []deployments.EnvironmentInput{
		{Name: "Con Espacio"}, {Name: "x", URL: "ftp://a"}, {Name: "x", URL: "https://u:p@a.example"}, {Name: "x", Position: 1000},
		{Name: "x", PeopleOnly: true}, {Name: "x", PeopleOnly: true, Deployers: []string{"nadie"}}, {Name: "x", PeopleOnly: true, Deployers: []string{"claude-ana"}},
	} {
		_, _, err := svc.SaveEnvironment(ctx, f.pub, ana, bad)
		wantKind(t, "entorno inválido "+bad.Name, err, deployments.KindInvalid, "")
	}

	// Solo las personas elegidas: ni otra persona con permiso ni un agente.
	if _, _, err := svc.SaveEnvironment(ctx, f.pub, ana, deployments.EnvironmentInput{Name: "produccion", PeopleOnly: true, Deployers: []string{"beto"}}); err != nil {
		t.Fatal(err)
	}
	for _, who := range []deployments.Who{ana, bot} {
		_, err := svc.Request(ctx, f.pub, who, deployments.Request{Environment: "produccion", Tx: 2})
		wantKind(t, "no elegido", err, deployments.KindForbidden, "")
	}
	for _, tx := range []uint64{2, 4} {
		d, err := svc.Request(ctx, f.pub, beto, deployments.Request{Environment: "produccion", Tx: tx})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SetState(ctx, f.pub, beto, d.ID, deployments.StateOK, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	revertTo := func() uint64 {
		t.Helper()
		envs, err := svc.Overview(ctx, f.pub, 5)
		if err != nil || len(envs) != 1 {
			t.Fatalf("resumen: %+v %v", envs, err)
		}
		return envs[0].RevertTx
	}
	if got := revertTo(); got != 2 {
		t.Fatalf("se puede volver a @%d", got)
	}
	back, err := svc.Rollback(ctx, f.pub, beto, "produccion")
	if err != nil || back.Tx != 2 || !back.Rollback {
		t.Fatalf("volver: %+v %v", back, err)
	}
	_, err = svc.Rollback(ctx, f.pub, beto, "produccion")
	wantKind(t, "volver dos veces", err, deployments.KindConflict, "")
	if got := revertTo(); got != 0 {
		t.Fatalf("con la vuelta pedida no se ofrece otra: @%d", got)
	}

	// Un cambio está donde el @N desplegado es mayor o igual; una reversión ya subida se marca.
	in, err := svc.Where(ctx, f.pub, 3)
	if err != nil || len(in) != 1 || in[0].Environment != "produccion" || in[0].Reverted {
		t.Fatalf("dónde está @3: %+v %v", in, err)
	}
	if in, err = svc.Where(ctx, f.pub, 5); err != nil || len(in) != 0 {
		t.Fatalf("dónde está @5: %+v %v", in, err)
	}
	revert := func(tx, of int64) {
		t.Helper()
		if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: tx, Parent: tx - 1, Kind: "revert", OfTx: &of, Agent: "jig", Motive: "deshace @" + strconv.FormatInt(of, 10), Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	deploy := func(tx uint64) {
		t.Helper()
		d, err := svc.Request(ctx, f.pub, beto, deployments.Request{Environment: "produccion", Tx: tx})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SetState(ctx, f.pub, beto, d.ID, deployments.StateOK, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	where := func(what string, reverted, stillOn bool) {
		t.Helper()
		in, err := svc.Where(ctx, f.pub, 3)
		if err != nil || len(in) != 1 || in[0].Reverted != reverted || in[0].StillOn != stillOn {
			t.Fatalf("@3 %s: %+v %v", what, in, err)
		}
	}
	revert(6, 3)
	where("revertido después de lo desplegado", false, true)
	deploy(6)
	where("con la reversión subida", true, false)
	revert(7, 6)
	where("devuelto en el tronco, no allí", true, false)
	deploy(7)
	where("devuelto y subido", false, false)
	list, _, err := svc.Changes(ctx, f.pub, 2, 7)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if want := map[uint64]uint64{6: 7}[c.Tx]; c.RevertedBy != want {
			t.Errorf("@%d revertido por @%d, se esperaba @%d", c.Tx, c.RevertedBy, want)
		}
	}

	// Tope de entornos.
	for i := 2; i <= deployments.MaxEnvironments; i++ {
		if _, _, err := svc.SaveEnvironment(ctx, f.pub, ana, deployments.EnvironmentInput{Name: "e" + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	_, _, err = svc.SaveEnvironment(ctx, f.pub, ana, deployments.EnvironmentInput{Name: "de-mas"})
	wantKind(t, "tope", err, deployments.KindConflict, "limit")

	// Quitar un entorno cancela lo abierto y conserva el historial.
	if err := svc.RemoveEnvironment(ctx, f.pub, ana, "produccion"); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Get(ctx, f.pub, back.ID)
	if err != nil || got.State != deployments.StateCancelled || !got.EnvRemoved || got.Environment != "produccion" {
		t.Fatalf("tras quitar: %+v %v", got, err)
	}
	all, _, err := svc.History(ctx, f.pub, nil, nil, 0)
	if err != nil || len(all) != 5 {
		t.Fatalf("historial: %d %v", len(all), err)
	}
}

func TestElTopeDeDesplieguesDiceCuandoVuelve(t *testing.T) {
	f := setup(t)
	svc := f.withDeployments(t)
	ctx := context.Background()
	f.seedTrunk(t, f.pub, 5)
	f.projectRole(t, f.pub, f.ana, "maintainer")
	ana := whoOf(f.ana)
	if _, _, err := svc.SaveEnvironment(ctx, f.pub, ana, deployments.EnvironmentInput{Name: "pruebas"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Request(ctx, f.pub, ana, deployments.Request{Environment: "pruebas", Tx: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO deployments (project_id, environment_id, tx, state, rollback, log_url, note, requested_by_id, requested_by, requested_agent, token_name, responsible_ids, replaces_tx)
		SELECT project_id, environment_id, tx, state, rollback, log_url, note, requested_by_id, requested_by, requested_agent, token_name, responsible_ids, replaces_tx
		FROM deployments, generate_series(2, $1::int) WHERE project_id = $2`, deployments.MaxPerDay, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Request(ctx, f.pub, ana, deployments.Request{Environment: "pruebas", Tx: 3})
	wantKind(t, "tope del día", err, deployments.KindRate, "rate_limited")
	if d := tope.RetryIn(err); d <= 0 || d > 24*time.Hour {
		t.Fatalf("falta la espera: %v", d)
	}
}
