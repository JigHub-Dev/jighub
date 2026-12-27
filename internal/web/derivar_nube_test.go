package web_test

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Derivar de una organización a otra con la seguridad por filas puesta: el servidor usa un pool como el del modo cloud (rol sin
// superusuario) y la siembra y las comprobaciones van con el de administración. bea es mantenedora de «acme» y no es de «equipo».
type deriveEnv struct {
	*env
	acme   store.Organization
	origin store.Project
}

func newDeriveEnv(t *testing.T) *deriveEnv {
	t.Helper()
	ctx := context.Background()
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	cfg := config.Config{Mode: config.ModeCloud, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, DataDir: t.TempDir()}
	jd := fakeJigd(t, t.TempDir())
	jd.RetryPause(time.Millisecond) // los `Busy` que se le piden al jig de mentira se repiten igual, sin los segundos de espera
	srv, err := web.New(rls.Maintenance(ctx, "prueba: arranque"), cfg, app, jd)
	if err != nil {
		t.Fatal(err)
	}
	q := store.New(admin)
	svc, _ := auth.New(admin, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: admin}
	equipo := mustOrg(t, e)
	origin, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: equipo.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	acme, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	bea := e.addUser(t, "bea", "", false)
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: acme.ID, UserID: bea.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "bea")
	return &deriveEnv{env: e, acme: acme, origin: origin}
}

func (e *deriveEnv) derive(t *testing.T, org, name string) string {
	t.Helper()
	w := e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {org}, "nombre": {name}})
	expect(t, w, 303)
	return w.Header().Get("Location")
}

func (e *deriveEnv) count(t *testing.T, table string, org uuid.UUID) (n int) {
	t.Helper()
	if err := e.pl.QueryRow(context.Background(), "SELECT count(*) FROM "+table+" WHERE org_id = $1", org).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *deriveEnv) nothingLeft(t *testing.T) {
	t.Helper()
	if p, r := e.count(t, "projects", e.acme.ID), e.count(t, "project_reservations", e.acme.ID); p != 0 || r != 0 {
		t.Errorf("no debía quedar nada en acme: %d proyectos, %d reservas", p, r)
	}
}

func TestDerivarAOtraOrganizacionConRLS(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	expect(t, e.get(t, "/equipo/jig/derivar"), 200, `value="acme"`)
	if to := e.derive(t, "acme", "jig-bea"); to != "/acme/jig-bea/primeros-pasos" {
		t.Fatalf("derivar a acme: %s", to)
	}
	// En la nube el nombre en jig lleva la organización destino.
	if len(lastJigd.copies) != 1 || lastJigd.copies[0] != "acme.jig-bea" {
		t.Fatalf("copias = %v", lastJigd.copies)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: e.acme.ID, Slug: "jig-bea"})
	if err != nil || p.JigdProject != "acme.jig-bea" || p.Visibility != "private" || p.OriginProjectID == nil || *p.OriginProjectID != e.origin.ID {
		t.Fatalf("derivado mal registrado: %+v %v", p, err)
	}
	var owner int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM project_roles WHERE project_id = $1 AND role = 'owner'`, p.ID).Scan(&owner); err != nil || owner != 1 {
		t.Errorf("quien deriva queda como dueño: %d %v", owner, err)
	}
	if n := e.count(t, "project_reservations", e.acme.ID); n != 0 {
		t.Errorf("la reserva se consume: %d", n)
	}
	expect(t, e.get(t, "/acme/jig-bea/derivados"), 200)
}

func TestDerivarSinPermisoOCupoNoPideLaCopia(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	if _, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "ajena", Name: "Ajena"}); err != nil {
		t.Fatal(err)
	}
	if to := e.derive(t, "ajena", "jig-bea"); to != "/equipo/jig/derivar" {
		t.Errorf("a una organización ajena: %s", to)
	}
	zero := int32(0)
	if err := e.q.UpsertQuotaOverride(ctx, store.UpsertQuotaOverrideParams{OrgID: e.acme.ID, Resource: "projects", LimitValue: &zero, Note: "prueba"}); err != nil {
		t.Fatal(err)
	}
	if to := e.derive(t, "acme", "jig-bea"); to != "/equipo/jig/derivar" {
		t.Errorf("sin cupo: %s", to)
	}
	if len(lastJigd.copies) != 0 {
		t.Errorf("no se pide la copia: %v", lastJigd.copies)
	}
	e.nothingLeft(t)
}

func TestDerivarSiJigFallaNoDejaResto(t *testing.T) {
	e := newDeriveEnv(t)
	lastJigd.copyFail = &jigd.Error{Code: "Busy", Message: "otra copia en curso"}
	if to := e.derive(t, "acme", "jig-bea"); to != "/equipo/jig/derivar" {
		t.Errorf("jig rechaza: %s", to)
	}
	e.nothingLeft(t)
	lastJigd.copyFail = nil
	if to := e.derive(t, "acme", "jig-bea"); to != "/acme/jig-bea/primeros-pasos" {
		t.Errorf("el nombre queda libre: %s", to)
	}
}

// jig copió pero la respuesta se perdió: jighub pregunta por el proyecto y lo registra.
func TestDerivarConRespuestaPerdida(t *testing.T) {
	e := newDeriveEnv(t)
	lastJigd.copyLost = true
	if to := e.derive(t, "acme", "jig-bea"); to != "/acme/jig-bea/primeros-pasos" {
		t.Fatalf("derivar: %s", to)
	}
	if n := e.count(t, "projects", e.acme.ID); n != 1 {
		t.Errorf("proyectos en acme: %d", n)
	}
}

// El proceso cayó entre la copia y el registro: queda una reserva vencida y el proyecto en jig. No se ve, no ocupa plaza ni
// nombre, y repetir lo registra sin volver a copiar.
func TestDerivarTrasUnIntentoAMedias(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `INSERT INTO project_reservations (org_id, slug, jigd_project, origin_project_id, expires_at)
		VALUES ($1, 'jig-bea', 'acme.jig-bea', $2, now() - interval '1 minute')`, e.acme.ID, e.origin.ID); err != nil {
		t.Fatal(err)
	}
	lastJigd.copies = append(lastJigd.copies, "acme.jig-bea")
	lastJigd.origins["acme.jig-bea"] = map[string]any{"project": "jig", "trunk": "principal", "cut_tx": 3, "share_store": "clone", "notes_copied": true}
	if to := e.derive(t, "acme", "jig-bea"); to != "/acme/jig-bea/primeros-pasos" {
		t.Fatalf("reintento: %s", to)
	}
	if len(lastJigd.copies) != 1 {
		t.Errorf("no se copia otra vez: %v", lastJigd.copies)
	}
	if p, r := e.count(t, "projects", e.acme.ID), e.count(t, "project_reservations", e.acme.ID); p != 1 || r != 0 {
		t.Errorf("tras el reintento: %d proyectos, %d reservas", p, r)
	}
}

// Un intento sin respuesta dejó su marca; si el reintento recibe una negativa de jig, la marca se conserva (la copia puede estar).
func TestDerivarHuerfanaConJigOcupado(t *testing.T) {
	e := newDeriveEnv(t)
	if _, err := e.pl.Exec(context.Background(), `INSERT INTO project_reservations (org_id, slug, jigd_project, origin_project_id, expires_at)
		VALUES ($1, 'jig-bea', 'acme.jig-bea', $2, now() - interval '1 minute')`, e.acme.ID, e.origin.ID); err != nil {
		t.Fatal(err)
	}
	lastJigd.copyFail = &jigd.Error{Code: "Busy", Message: "nombre en uso"}
	e.derive(t, "acme", "jig-bea")
	if n := e.count(t, "project_reservations", e.acme.ID); n != 1 {
		t.Errorf("la marca de la copia se conserva: %d reservas", n)
	}
}
