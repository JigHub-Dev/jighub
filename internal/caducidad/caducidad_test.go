package caducidad_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/caducidad"
	"jighub/internal/dbtest"
	"jighub/internal/notify"
	"jighub/internal/store"
)

const day = 24 * time.Hour

type env struct {
	t    *testing.T
	ctx  context.Context
	pool *pgxpool.Pool
	q    *store.Queries
	hub  *notify.Hub
	org  store.Organization
	// carmen es dueña de la organización; ana y bea, no.
	carmen, ana, bea store.User
}

func setup(t *testing.T) env {
	t.Helper()
	pool := dbtest.Pool(t)
	e := env{t: t, ctx: context.Background(), pool: pool, q: store.New(pool)}
	e.hub = notify.New(e.q, nil, nil)
	org, err := e.q.UpsertOrg(e.ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	e.org = org
	person := func(handle, role string) store.User {
		u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	e.carmen, e.ana, e.bea = person("carmen", "owner"), person("ana", "contributor"), person("bea", "contributor")
	return e
}

func (e env) token(u store.User, name string, ttl time.Duration, rotatedFrom *uuid.UUID) store.ApiToken {
	e.t.Helper()
	tok, err := e.q.CreateToken(e.ctx, store.CreateTokenParams{UserID: u.ID, Name: name, Prefix: "jh_pat_abcd", TokenHash: []byte(u.Handle + name + ttl.String()),
		Permissions: []string{"project.read"}, CreatedBy: &u.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(ttl), Valid: true}, RotatedFrom: rotatedFrom})
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// run hace lo que la vuelta del reloj, como si fuera dentro de `in`.
func (e env) run(in time.Duration, want int) {
	e.t.Helper()
	now := time.Now().Add(in)
	if err := caducidad.Settle(e.ctx, e.pool, now); err != nil {
		e.t.Fatal(err)
	}
	n, err := caducidad.Publish(e.ctx, e.pool, e.hub, now, caducidad.PerPass)
	if err != nil || n != want {
		e.t.Fatalf("en %v: %d avisos (%v), quería %d", in, n, err, want)
	}
}

type notice struct{ Handle, Title, State, Href string }

func (e env) notices() []notice {
	e.t.Helper()
	rows, err := e.pool.Query(e.ctx, `SELECT u.handle, n.title, n.state, n.href FROM notifications n JOIN users u ON u.id = n.user_id
		WHERE n.kind = 'caducidad' ORDER BY n.id, u.handle`)
	if err != nil {
		e.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[notice])
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestUnaVezPorEtapaALaTitular(t *testing.T) {
	e := setup(t)
	e.token(e.ana, "ci", 30*day, nil)
	e.token(e.ana, "de un rato", 2*time.Hour, nil)
	e.run(0, 0) // el corto no avisa al nacer
	e.run(25*day, 1)
	e.run(25*day, 0)
	got := e.notices()
	if len(got) != 1 || got[0].Handle != "ana" || got[0].Href != "/ajustes/tokens" || !strings.HasPrefix(got[0].Title, "Tu token «ci» caduca el ") {
		t.Fatalf("por caducar: %+v", got)
	}
	e.run(31*day, 1)
	e.run(31*day, 0)
	got = e.notices()
	if len(got) != 2 || got[0].State != "hecha" || got[1].State != "nueva" || !strings.HasPrefix(got[1].Title, "Tu token «ci» caducó el ") {
		t.Fatalf("caducado: %+v", got)
	}
	e.run(40*day, 0) // lo de hace más de tres días ya no es noticia
}

func TestNadaTrasRevocarYRotarEmpiezaDeNuevo(t *testing.T) {
	e := setup(t)
	revoked := e.token(e.ana, "revocado", 30*day, nil)
	old := e.token(e.ana, "rotado", 30*day, nil)
	e.run(25*day, 2)
	if _, err := e.q.RevokeToken(e.ctx, store.RevokeTokenParams{ID: revoked.ID, UserID: e.ana.ID, RevokedBy: &e.ana.ID}); err != nil {
		t.Fatal(err)
	}
	e.token(e.ana, "rotado", 60*day, &old.ID)
	e.run(25*day, 0)
	for _, n := range e.notices() {
		if n.State != "hecha" {
			t.Fatalf("sigue abierto: %+v", n)
		}
	}
	e.run(31*day, 0) // ni el revocado ni el sustituido avisan al caducar
	e.run(55*day, 1) // el nuevo tiene su propia cuenta
}

func TestLoDeLaOrganizacionSoloASusDuenas(t *testing.T) {
	e := setup(t)
	bot, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "bot", DisplayName: "Bot", ResponsibleOrgID: &e.org.ID, CreatedBy: &e.carmen.ID})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "mio", DisplayName: "Mío", ResponsibleUserID: &e.bea.ID, CreatedBy: &e.bea.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.token(bot, "despliegue", 30*day, nil)
	e.token(mine, "portátil", 30*day, nil)
	now := time.Now()
	scim, err := e.q.CreateScimToken(e.ctx, store.CreateScimTokenParams{OrgID: e.org.ID, Name: "okta", TokenHash: []byte("scim"), DefaultRole: "contributor",
		CreatedBy: &e.carmen.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true}, ExpiresAt: pgtype.Timestamptz{Time: now.Add(30 * day), Valid: true}})
	if err != nil {
		t.Fatal(err)
	}
	e.run(25*day, 3)
	byHref := map[string]string{}
	for _, n := range e.notices() {
		byHref[n.Href] += n.Handle
	}
	want := map[string]string{"/orgs/equipo/agentes/bot": "carmen", "/ajustes/agentes/mio": "bea", "/orgs/equipo/seguridad/scim": "carmen"}
	if len(byHref) != len(want) {
		t.Fatalf("avisos: %v", byHref)
	}
	for href, who := range want {
		if byHref[href] != who {
			t.Fatalf("%s llegó a %q, no a %q", href, byHref[href], who)
		}
	}
	if _, err := e.q.RevokeScimToken(e.ctx, store.RevokeScimTokenParams{ID: scim.ID, OrgID: e.org.ID, RevokedBy: &e.carmen.ID}); err != nil {
		t.Fatal(err)
	}
	e.run(31*day, 2)
}

func TestCuentaDesactivadaYCorreoApagado(t *testing.T) {
	e := setup(t)
	for _, u := range []store.User{e.ana, e.bea, e.carmen} {
		email := u.Handle + "@ejemplo.test"
		if err := e.q.SetUserEmail(e.ctx, store.SetUserEmailParams{ID: u.ID, Email: &email}); err != nil {
			t.Fatal(err)
		}
		e.token(u, "ci", 30*day, nil)
	}
	if err := e.q.SetUserDisabled(e.ctx, store.SetUserDisabledParams{ID: e.carmen.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := notify.Unsubscribe(e.ctx, e.q, e.bea.ID, notify.CatExpiry); err != nil {
		t.Fatal(err)
	}
	e.run(25*day, 2)
	var to []string
	m := &notify.Mailer{Q: e.q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: "https://hub.test", UnsubKey: []byte("clave de prueba")},
		Transport: func(addr, _, body, _, _ string) error {
			if strings.Contains(body, "jh_pat_") {
				t.Errorf("el correo lleva el prefijo del token: %s", body)
			}
			to = append(to, addr)
			return nil
		}}
	if _, err := m.Flush(e.ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(to, []string{"ana@ejemplo.test"}) {
		t.Fatalf("correos a %v", to)
	}
}
