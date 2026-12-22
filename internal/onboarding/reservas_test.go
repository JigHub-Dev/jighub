package onboarding_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Crear e importar en modo cloud con la seguridad por filas puesta: primero se aparta en la base y después se escribe en jig.
// No necesitan un jigd de verdad.

type jigFalso struct {
	onboarding.Jigd // lo que estas pruebas no usan
	names           []string
	writes          int
	fail            error             // lo que contesta ProjectCreate
	lost            string            // el `id` del pedido que no tuvo respuesta
	mine            map[string]string // `id` de cada pedido que escribió algo → qué proyecto
}

func (j *jigFalso) Projects(context.Context) ([]string, error) { return j.names, nil }

// ProjectCreate imita a jigd: el mismo `id` recibe la respuesta de la primera vez y un nombre ya usado es un Conflict.
func (j *jigFalso) ProjectCreate(ctx context.Context, project string, _ map[string]string, _, _ string) (jigd.Created, error) {
	id := jigd.RequestID(ctx)
	if j.mine[id] == project {
		return jigd.Created{}, nil
	}
	if j.fail != nil {
		j.lost = id
		return jigd.Created{}, j.fail
	}
	if slices.Contains(j.names, project) {
		return jigd.Created{}, &jigd.Error{Code: "Conflict", Message: "ya existe"}
	}
	j.writes++
	j.wrote(id, project)
	return jigd.Created{}, nil
}

func (j *jigFalso) wrote(id, project string) {
	if j.mine == nil {
		j.mine = map[string]string{}
	}
	j.names, j.mine[id] = append(j.names, project), project
}

func (j *jigFalso) ProjectInfo(_ context.Context, project string) (jigd.Info, error) {
	if !slices.Contains(j.names, project) {
		return jigd.Info{}, &jigd.Error{Code: "NotFound"}
	}
	return jigd.Info{Project: project, CreatedUnixMs: time.Now().UnixMilli()}, nil
}

type rlsEnv struct {
	admin *pgxpool.Pool
	q     *store.Queries
	svc   *onboarding.Service
	jig   *jigFalso
	org   store.Organization
	c     accounts.Caller
	ctx   context.Context // como /nuevo e /importar: mantenimiento
}

func newRLSEnv(t *testing.T) *rlsEnv {
	t.Helper()
	ctx := context.Background()
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	q := store.New(admin)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "dueno", DisplayName: "Dueño"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	jig := &jigFalso{}
	aq := store.New(app)
	svc := &onboarding.Service{Pool: app, Q: aq, Authz: authz.New(aq), JD: jig, Cloud: true, WorkDir: t.TempDir(), Quota: quota.New(app, true),
		Policy:  onboarding.Policy{AllowHTTP: true, AllowPrivate: true},
		Enqueue: func(context.Context, pgx.Tx, uuid.UUID) error { return nil }}
	return &rlsEnv{admin: admin, q: q, svc: svc, jig: jig, org: org, c: accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.7"},
		ctx: rls.Maintenance(ctx, "prueba")}
}

func (e *rlsEnv) create(name string) (store.Project, error) {
	return e.svc.Create(e.ctx, e.c, onboarding.NewProject{Org: e.org, Name: name, Visibility: "private"})
}

func (e *rlsEnv) limit(t *testing.T, n int32) {
	t.Helper()
	if err := e.q.UpsertQuotaOverride(context.Background(), store.UpsertQuotaOverrideParams{OrgID: e.org.ID, Resource: "projects", LimitValue: &n, Note: "prueba"}); err != nil {
		t.Fatal(err)
	}
}

func (e *rlsEnv) rows(t *testing.T, table string) (n int) {
	t.Helper()
	if err := e.admin.QueryRow(context.Background(), "SELECT count(*) FROM "+table+" WHERE org_id = $1", e.org.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCrearApartaAntesDeEscribirEnJig(t *testing.T) {
	e := newRLSEnv(t)
	e.limit(t, 0)
	if _, err := e.create("uno"); accounts.KindOf(err) != accounts.KindQuota {
		t.Fatalf("sin cupo: %v", err)
	}
	if e.jig.writes != 0 {
		t.Error("sin cupo no se escribe en jig")
	}
	e.limit(t, 1)
	e.jig.fail = &jigd.Error{Code: "InvalidArgument", Message: "no"}
	if _, err := e.create("uno"); err == nil {
		t.Fatal("jig rechazó y no hubo error")
	}
	if p, r := e.rows(t, "projects"), e.rows(t, "project_reservations"); p != 0 || r != 0 {
		t.Errorf("sin resto: %d proyectos, %d reservas", p, r)
	}
	e.jig.fail = nil
	p, err := e.create("uno")
	if err != nil || p.JigdProject != "acme.uno" {
		t.Fatalf("crear: %+v %v", p, err)
	}
	if r := e.rows(t, "project_reservations"); r != 0 {
		t.Errorf("la reserva se consume: %d", r)
	}
}

// jigd no contestó: la reserva queda vencida (no bloquea ni cuenta) y el reintento registra lo que jig sí escribió.
func TestCrearTrasUnaRespuestaPerdida(t *testing.T) {
	e := newRLSEnv(t)
	e.limit(t, 1)
	e.jig.fail = errors.New("conexión cortada")
	if _, err := e.create("uno"); err == nil {
		t.Fatal("sin respuesta de jig y sin proyecto: debía fallar")
	}
	var live int
	if err := e.admin.QueryRow(context.Background(), "SELECT count(*) FROM project_reservations WHERE expires_at > now()").Scan(&live); err != nil || live != 0 {
		t.Errorf("reservas vivas: %d %v", live, err)
	}
	e.jig.wrote(e.jig.lost, "acme.uno") // terminó de escribirlo después
	e.jig.fail = nil
	if _, err := e.create("uno"); err != nil {
		t.Fatalf("reintento: %v", err)
	}
	if e.jig.writes != 0 || e.rows(t, "projects") != 1 {
		t.Errorf("se registra sin escribir otra vez: %d escrituras", e.jig.writes)
	}
}

// Ataque: se deja a medias un nombre libre, otro lo crea en jig y el primero reintenta para quedárselo.
func TestAtaqueReintentarSobreElProyectoDeOtro(t *testing.T) {
	e := newRLSEnv(t)
	e.jig.fail = errors.New("conexión cortada")
	if _, err := e.create("uno"); err == nil {
		t.Fatal("debía fallar")
	}
	e.jig.names, e.jig.fail = append(e.jig.names, "acme.uno"), nil // lo escribió otro pedido
	if _, err := e.create("uno"); accounts.KindOf(err) != accounts.KindConflict {
		t.Fatalf("el proyecto de otro no se registra: %v", err)
	}
	if p := e.rows(t, "projects"); p != 0 {
		t.Errorf("sin fila: %d", p)
	}
}

// Ataque: otra organización conserva la fila de un nombre que jig ya no tiene; volver a crearlo enseñaría el código nuevo en esa
// fila. Con la seguridad por filas puesta la fila ajena no se ve, así que se mira en toda la instalación.
func TestAtaqueRecrearUnNombreQueOtraOrganizacionConserva(t *testing.T) {
	e := newRLSEnv(t)
	otra, err := e.q.UpsertOrg(context.Background(), store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: otra.ID, Slug: "viejo", Name: "Viejo", JigdProject: "acme.uno", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.create("uno"); accounts.KindOf(err) != accounts.KindConflict {
		t.Fatalf("nombre registrado en otra organización: %v", err)
	}
	if e.jig.writes != 0 {
		t.Error("no se escribe en jig")
	}
}

// Una importación en curso ocupa plaza y nombre, así que no puede fallar por cuota después de que jig la escriba.
func TestImportacionEnCursoOcupaPlaza(t *testing.T) {
	e := newRLSEnv(t)
	e.limit(t, 1)
	start := func(name string) error {
		_, err := e.svc.StartImport(e.ctx, e.c, onboarding.ImportRequest{Org: e.org, URL: "http://127.0.0.1:1/x.git", Name: name, Visibility: "private"})
		return err
	}
	if err := start("uno"); err != nil {
		t.Fatal(err)
	}
	if err := start("dos"); accounts.KindOf(err) != accounts.KindQuota {
		t.Errorf("la segunda no cabe: %v", err)
	}
	if _, err := e.create("tres"); accounts.KindOf(err) != accounts.KindQuota {
		t.Errorf("crear tampoco cabe: %v", err)
	}
	if e.jig.writes != 0 {
		t.Error("no se escribe en jig")
	}
}
