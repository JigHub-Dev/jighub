package deployments_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/citrust"
	"jighub/internal/dbtest"
	"jighub/internal/deployments"
	"jighub/internal/store"
)

type env struct {
	ctx     context.Context
	pool    *pgxpool.Pool
	q       *store.Queries
	svc     *deployments.Service
	org     store.Organization
	p       store.Project // público: ver el proyecto no basta para ver sus despliegues
	owner   store.User    // maintainer
	actions []string      // lo que se avisó por OnEvent
}

func setup(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	e := &env{ctx: context.Background(), pool: pool, q: store.New(pool)}
	var err error
	if e.org, err = e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"}); err != nil {
		t.Fatal(err)
	}
	if e.p, err = e.q.CreateProject(e.ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: "app", Name: "app", JigdProject: "app-despliegues", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	for tx := int64(1); tx <= 5; tx++ {
		if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{ProjectID: e.p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "x", Motive: "cambio", Files: 1,
			LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	e.svc = deployments.New(e.q, pool, authz.New(e.q), audit.New(e.q))
	e.svc.OnEvent = func(_ context.Context, _ store.Project, _ deployments.Deployment, action string, _ deployments.Who) {
		e.actions = append(e.actions, action)
	}
	e.owner = e.user(t, "olga", "maintainer")
	return e
}

// user crea una persona, con ese rol en el proyecto (vacío: sin ninguno).
func (e *env) user(t *testing.T, handle, role string) store.User {
	t.Helper()
	u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	e.role(t, u, role)
	return u
}

func (e *env) role(t *testing.T, u store.User, role string) {
	t.Helper()
	if role == "" {
		return
	}
	if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.p.ID, UserID: &u.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) agent(t *testing.T, handle string, responsible store.User) store.User {
	t.Helper()
	a, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: handle, DisplayName: handle, ResponsibleUserID: &responsible.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.role(t, a, "contributor")
	return a
}

func (e *env) environment(t *testing.T, in deployments.EnvironmentInput) {
	t.Helper()
	if _, _, err := e.svc.SaveEnvironment(e.ctx, e.p, who(e.owner), in); err != nil {
		t.Fatal(err)
	}
}

func (e *env) request(t *testing.T, w deployments.Who, environment string, tx uint64) deployments.Deployment {
	t.Helper()
	d, err := e.svc.Request(e.ctx, e.p, w, deployments.Request{Environment: environment, Tx: tx})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func who(u store.User) deployments.Who { return deployments.Who{Actor: authz.ActorOf(u)} }

// withToken es who con un token que solo lleva esos permisos y que emitió issuer.
func withToken(u, issuer store.User, perms ...authz.Action) deployments.Who {
	sc := authz.TokenScope{Permissions: map[authz.Action]bool{}, Issuer: &issuer.ID}
	for _, p := range perms {
		sc.Permissions[p] = true
	}
	return deployments.Who{Actor: authz.ActorOf(u).WithToken(sc), TokenName: "prueba"}
}

func wantKind(t *testing.T, what string, err error, kind deployments.Kind, code string) {
	t.Helper()
	var e *deployments.Error
	if !errors.As(err, &e) || e.Kind != kind || (code != "" && e.Code != code) {
		t.Errorf("%s: se esperaba %d %s y llegó %v", what, kind, code, err)
	}
}

func TestQuienDespliega(t *testing.T) {
	e := setup(t)
	dev, reader, stranger := e.user(t, "dani", "contributor"), e.user(t, "rita", "reader"), e.user(t, "fran", "")
	bot := e.agent(t, "claude-dani", dev)
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas"})
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", PeopleOnly: true, Deployers: []string{"dani"}})
	envs, err := e.svc.Environments(e.ctx, e.p)
	if err != nil {
		t.Fatal(err)
	}
	disabled := who(dev)
	disabled.Actor.Disabled = true
	for _, c := range []struct {
		name             string
		who              deployments.Who
		pruebas, chosenN bool // puede en pruebas y en el de personas elegidas
	}{
		{"maintainer no elegida", who(e.owner), true, false},
		{"contributor elegido", who(dev), true, true},
		{"agente contributor", who(bot), true, false},
		{"lector", who(reader), false, false},
		{"con cuenta y sin rol", who(stranger), false, false},
		{"anónimo", deployments.Who{}, false, false},
		{"cuenta suspendida", disabled, false, false},
		{"token sin project.deploy", withToken(dev, dev, authz.ProjectRead, authz.ProjectLand), false, false},
		{"token con project.deploy", withToken(dev, dev, authz.ProjectRead, authz.ProjectDeploy), true, true},
	} {
		may := e.svc.Deploys(e.ctx, e.p, envs, c.who)
		if may["pruebas"] != c.pruebas || may["produccion"] != c.chosenN {
			t.Errorf("%s: %v", c.name, may)
		}
		for name, ok := range map[string]bool{"pruebas": c.pruebas, "produccion": c.chosenN} {
			_, err := e.svc.Request(e.ctx, e.p, c.who, deployments.Request{Environment: name, Tx: 1})
			if ok && err != nil {
				t.Errorf("%s en %s: %v", c.name, name, err)
			} else if !ok {
				wantKind(t, c.name+" en "+name, err, deployments.KindForbidden, "")
			}
		}
	}

	// Quien sale del proyecto sigue en la lista de elegidas y deja de poder.
	if _, err := e.pool.Exec(e.ctx, "DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2", e.p.ID, dev.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Request(e.ctx, e.p, who(dev), deployments.Request{Environment: "produccion", Tx: 1})
	wantKind(t, "quien salió del proyecto", err, deployments.KindForbidden, "")

	archived := e.p
	archived.ArchivedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	_, err = e.svc.Request(e.ctx, archived, who(e.owner), deployments.Request{Environment: "pruebas", Tx: 1})
	wantKind(t, "archivado", err, deployments.KindConflict, "archived")
	_, err = e.svc.Request(e.ctx, e.p, who(e.owner), deployments.Request{Environment: "pruebas", Tx: 9})
	wantKind(t, "@N que no está", err, deployments.KindInvalid, "")
}

func TestQuienAprueba(t *testing.T) {
	e := setup(t)
	responsible, launcher, issuer := e.user(t, "rosa", "maintainer"), e.user(t, "luis", "maintainer"), e.user(t, "ines", "maintainer")
	dev := e.user(t, "dani", "contributor")
	bot := e.agent(t, "claude-rosa", responsible)
	// Luis le dio a ese agente una credencial: cuenta como suyo aunque no responda de él.
	if _, err := e.q.CreateToken(e.ctx, store.CreateTokenParams{UserID: bot.ID, Name: "t", Prefix: "jh_luis", TokenHash: []byte("luis"),
		Permissions: []string{string(authz.ProjectDeploy)}, CreatedBy: &launcher.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", NeedsApproval: true})

	d := e.request(t, withToken(bot, issuer, authz.ProjectRead, authz.ProjectDeploy), "produccion", 3)
	if d.State != deployments.StateRequested || !d.Agent {
		t.Fatalf("pedido: %+v", d)
	}
	for _, c := range []struct {
		name string
		who  deployments.Who
		code string
	}{
		{"el propio agente", who(bot), "forbidden"},
		{"otro agente", who(e.agent(t, "claude-olga", e.owner)), "forbidden"},
		{"contributor", who(dev), "forbidden"},
		{"token personal con project.approve", withToken(e.owner, e.owner, authz.ProjectRead, authz.ProjectApprove), "approve_on_web"},
		{"token del agente", withToken(bot, issuer, authz.ProjectRead, authz.ProjectDeploy), "approve_on_web"},
		{"quien responde del agente", who(responsible), "own_change"},
		{"quien le dio una credencial", who(launcher), "own_change"},
		{"quien emitió el token del pedido", who(issuer), "own_change"},
	} {
		_, err := e.svc.Decide(e.ctx, e.p, c.who, d.ID, true, "", 0)
		wantKind(t, c.name, err, deployments.KindForbidden, c.code)
	}
	_, err := e.svc.Decide(e.ctx, e.p, withToken(e.owner, e.owner, authz.ProjectRead, authz.ProjectApprove), d.ID, false, "", 0)
	wantKind(t, "negar con token", err, deployments.KindForbidden, "approve_on_web")
	got, err := e.svc.Decide(e.ctx, e.p, who(e.owner), d.ID, true, "", 0)
	if err != nil || got.State != deployments.StateAuthorized || got.DecidedBy != "olga" || got.DecidedAt.IsZero() {
		t.Fatalf("visto bueno: %+v %v", got, err)
	}
	_, err = e.svc.Decide(e.ctx, e.p, who(e.owner), d.ID, false, "", 0)
	wantKind(t, "decidir dos veces", err, deployments.KindConflict, "")

	// Lo que pide una persona no lo aprueba ella.
	d = e.request(t, who(responsible), "produccion", 3)
	_, err = e.svc.Decide(e.ctx, e.p, who(responsible), d.ID, true, "", 0)
	wantKind(t, "lo suyo", err, deployments.KindForbidden, "own_change")
	got, err = e.svc.Decide(e.ctx, e.p, who(e.owner), d.ID, false, "  todavía no  ", 0)
	if err != nil || got.State != deployments.StateRejected || got.OutcomeNote != "todavía no" {
		t.Fatalf("rechazo: %+v %v", got, err)
	}
	_, err = e.svc.SetState(e.ctx, e.p, who(responsible), d.ID, deployments.StateRunning, "", "")
	wantKind(t, "empezar lo rechazado", err, deployments.KindConflict, "")

	// Quien pasa a responder del agente después del pedido tampoco puede.
	d = e.request(t, who(bot), "produccion", 4)
	if _, err := e.pool.Exec(e.ctx, "UPDATE users SET responsible_user_id = $1 WHERE id = $2", e.owner.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Decide(e.ctx, e.p, who(e.owner), d.ID, true, "", 0)
	wantKind(t, "responsable nueva", err, deployments.KindForbidden, "own_change")
}

func TestEstados(t *testing.T) {
	e := setup(t)
	dev := e.user(t, "dani", "contributor")
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas"})
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", NeedsApproval: true})
	to := func(d deployments.Deployment, state string) error {
		_, err := e.svc.SetState(e.ctx, e.p, who(dev), d.ID, state, "", "")
		return err
	}
	for _, path := range [][]string{
		{deployments.StateRunning, deployments.StateOK},
		{deployments.StateRunning, deployments.StateFailed},
		{deployments.StateRunning, deployments.StateCancelled},
		{deployments.StateOK},
		{deployments.StateFailed},
		{deployments.StateCancelled},
	} {
		d := e.request(t, who(dev), "pruebas", 2)
		if d.State != deployments.StateAuthorized {
			t.Fatalf("sin visto bueno nace autorizado: %s", d.State)
		}
		states := []string{deployments.StateAuthorized}
		for _, step := range path {
			if err := to(d, step); err != nil {
				t.Fatalf("%v: %s: %v", path, step, err)
			}
			states = append(states, step)
		}
		// Terminado no se mueve.
		for _, state := range []string{deployments.StateRunning, deployments.StateOK, deployments.StateFailed, deployments.StateCancelled} {
			wantKind(t, "después de "+path[len(path)-1]+" a "+state, to(d, state), deployments.KindConflict, "")
		}
		events, err := e.svc.Events(e.ctx, e.p, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, ev := range events {
			got = append(got, ev.State)
		}
		if !slices.Equal(got, states) {
			t.Errorf("eventos: %v, se esperaba %v", got, states)
		}
	}

	d := e.request(t, who(dev), "produccion", 2)
	for _, state := range []string{deployments.StateRunning, deployments.StateOK, deployments.StateFailed} {
		wantKind(t, "pedido a "+state, to(d, state), deployments.KindConflict, "")
	}
	for _, state := range []string{deployments.StateRequested, deployments.StateAuthorized, deployments.StateRejected, "otro"} {
		wantKind(t, "SetState no da "+state, to(d, state), deployments.KindInvalid, "")
	}
	e.actions = nil
	if _, err := e.svc.Decide(e.ctx, e.p, who(e.owner), d.ID, true, "", 0); err != nil {
		t.Fatal(err)
	}
	if err := to(d, deployments.StateRunning); err != nil {
		t.Fatal(err)
	}
	if want := []string{deployments.ActionAuthorized, deployments.ActionStatus}; !slices.Equal(e.actions, want) {
		t.Errorf("avisos: %v, se esperaba %v", e.actions, want)
	}

	// Proteger un entorno no deja empezar lo que se autorizó sin visto bueno.
	d = e.request(t, who(dev), "pruebas", 3)
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas", NeedsApproval: true})
	wantKind(t, "autorizado sin visto bueno", to(d, deployments.StateRunning), deployments.KindConflict, "")
	if err := to(d, deployments.StateCancelled); err != nil {
		t.Fatal(err)
	}

	// En un entorno de otras personas, quien ajusta el proyecto puede cancelar, y nada más.
	other := e.user(t, "pepa", "contributor")
	e.environment(t, deployments.EnvironmentInput{Name: "solo-dani", PeopleOnly: true, Deployers: []string{"dani"}})
	d = e.request(t, who(dev), "solo-dani", 3)
	_, err := e.svc.SetState(e.ctx, e.p, who(other), d.ID, deployments.StateCancelled, "", "")
	wantKind(t, "cancelar sin ser nadie", err, deployments.KindForbidden, "")
	_, err = e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateOK, "", "")
	wantKind(t, "marcar sin ser elegida", err, deployments.KindForbidden, "")
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateCancelled, "", ""); err != nil {
		t.Fatal(err)
	}
}

// Un fallo se ve en el entorno sin cambiar lo puesto; un intento bueno posterior lo quita y lo cancelado no es un intento.
func TestUltimoIntentoFallido(t *testing.T) {
	e := setup(t)
	dev := e.user(t, "dani", "contributor")
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas"})
	deploy := func(tx uint64, state string) {
		t.Helper()
		d := e.request(t, who(dev), "pruebas", tx)
		if _, err := e.svc.SetState(e.ctx, e.p, who(dev), d.ID, state, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, current, failed uint64) {
		t.Helper()
		list, err := e.svc.Overview(e.ctx, e.p, 3)
		if err != nil {
			t.Fatal(err)
		}
		var c, f uint64
		if list[0].Current != nil {
			c = list[0].Current.Tx
		}
		if list[0].Failed != nil {
			f = list[0].Failed.Tx
		}
		if c != current || f != failed {
			t.Errorf("%s: puesto @%d y fallido @%d, se esperaba @%d y @%d", what, c, f, current, failed)
		}
		// El resumen de la portada dice lo mismo que la vista entera en lo que enseña.
		short, err := e.svc.Summary(e.ctx, e.p, 3)
		if err != nil {
			t.Fatal(err)
		}
		if len(short) != len(list) {
			t.Fatalf("%s: el resumen trae %d entornos y la vista %d", what, len(short), len(list))
		}
		for i, s := range short {
			if o := list[i]; s.Name != o.Name || s.Behind != o.Behind || !reflect.DeepEqual(s.Current, o.Current) || !reflect.DeepEqual(s.Failed, o.Failed) {
				t.Errorf("%s: el resumen de %s no coincide: %+v y %+v", what, o.Name, s, o)
			}
		}
	}
	deploy(1, deployments.StateFailed)
	check("solo un fallo", 0, 1)
	deploy(2, deployments.StateOK)
	check("bueno después", 2, 0)
	deploy(3, deployments.StateFailed)
	deploy(3, deployments.StateCancelled)
	check("fallo y cancelado", 2, 3)
}

// La nota del cierre es la de cómo acabó: la que se manda al empezar queda solo en sus eventos.
func TestNotaDeCierre(t *testing.T) {
	e := setup(t)
	dev := e.user(t, "dani", "contributor")
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas"})
	d := e.request(t, who(dev), "pruebas", 1)
	if _, err := e.svc.SetState(e.ctx, e.p, who(dev), d.ID, deployments.StateRunning, "empieza", ""); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.SetState(e.ctx, e.p, who(dev), d.ID, deployments.StateFailed, "se cayó", "")
	if err != nil || got.OutcomeNote != "se cayó" {
		t.Fatalf("nota de cierre: %q %v", got.OutcomeNote, err)
	}
}

// La base admite en una política de CI todo lo que el canje reconoce, también project.deploy, que ya no se ofrece pero siguen
// teniendo las políticas de antes.
func TestPoliticaDeCIConDespliegue(t *testing.T) {
	e := setup(t)
	bot := e.agent(t, "claude-olga", e.owner)
	var perms []string
	for _, a := range citrust.Grantable {
		perms = append(perms, string(a))
	}
	if !slices.Contains(perms, string(authz.ProjectDeploy)) {
		t.Fatalf("una política no puede desplegar: %v", perms)
	}
	if _, err := e.q.CreateTrustPolicy(e.ctx, store.CreateTrustPolicyParams{OrgID: e.org.ID, Name: "subidas", Issuer: "https://ci.example.com",
		Audience: "jighub", Conditions: []byte(`{"sub":"repo"}`), AgentID: bot.ID, Permissions: perms, TtlSeconds: 300, CreatedBy: &e.owner.ID}); err != nil {
		t.Fatal(err)
	}
}

// Un equipo elegido despliega; sus agentes no, y salir del equipo quita el derecho.
func TestEquipoQueDespliega(t *testing.T) {
	e := setup(t)
	dev, other := e.user(t, "dani", "contributor"), e.user(t, "rita", "contributor")
	team, err := e.q.CreateTeam(e.ctx, store.CreateTeamParams{OrgID: e.org.ID, Slug: "guardia", Name: "Guardia"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddTeamMember(e.ctx, store.AddTeamMemberParams{TeamID: team.ID, OrgID: e.org.ID, UserID: dev.ID}); err != nil {
		t.Fatal(err)
	}
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", PeopleOnly: true, Deployers: []string{"equipo/guardia"}})
	env, err := e.svc.Environment(e.ctx, e.p, "produccion")
	if err != nil {
		t.Fatal(err)
	}
	if names := env.DeployerNames(); len(names) != 1 || names[0] != "equipo/guardia" {
		t.Fatalf("elegidos: %v", names)
	}
	e.request(t, who(dev), "produccion", 1)
	_, err = e.svc.Request(e.ctx, e.p, who(other), deployments.Request{Environment: "produccion", Tx: 2})
	wantKind(t, "quien no está en el equipo", err, deployments.KindForbidden, "")
	_, _, err = e.svc.SaveEnvironment(e.ctx, e.p, who(e.owner), deployments.EnvironmentInput{Name: "malo", PeopleOnly: true, Deployers: []string{"equipo/nadie"}})
	wantKind(t, "equipo que no existe", err, deployments.KindInvalid, "invalid")
}

// Un token limitado a un entorno no despliega ni bloquea en otro, aunque su titular pueda.
func TestTokenLimitadoAUnEntorno(t *testing.T) {
	e := setup(t)
	dev := e.user(t, "dani", "contributor")
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas", Position: 1})
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", Position: 2})
	w := withToken(dev, dev, authz.ProjectRead, authz.ProjectDeploy)
	w.Actor.Token.DeployEnvironments = []string{"pruebas"}
	e.request(t, w, "pruebas", 2)
	_, err := e.svc.Request(e.ctx, e.p, w, deployments.Request{Environment: "produccion", Tx: 2})
	wantKind(t, "otro entorno", err, deployments.KindForbidden, "")
	_, err = e.svc.Lock(e.ctx, e.p, w, "produccion", "no toca")
	wantKind(t, "bloquear otro entorno", err, deployments.KindForbidden, "")
}
