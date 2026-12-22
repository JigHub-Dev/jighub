package autoria_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

type env struct {
	ctx       context.Context
	pool      *pgxpool.Pool
	q         *store.Queries
	svc       *autoria.Service
	org       store.Organization
	proj      store.Project
	ana, beto store.User // ana administra la organización
	robot     store.User // agente de ana
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	e := &env{ctx: ctx, pool: pool, q: q, svc: &autoria.Service{Pool: pool, Q: q, Authz: authz.New(q)}}
	var err error
	if e.org, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	if e.proj, err = q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "uno", Name: "uno", JigdProject: "uno", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.ana, e.beto = e.user(t, "ana"), e.user(t, "beto")
	if e.robot, err = q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &e.ana.ID}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, "INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'owner'), ($1, $3, 'contributor')", e.org.ID, e.ana.ID, e.beto.ID)
	return e
}

func (e *env) user(t *testing.T, handle string) store.User {
	t.Helper()
	u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *env) sql(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(e.ctx, q, args...); err != nil {
		t.Fatal(err)
	}
}

// land deja un @N en el índice, como lo declara jig.
func (e *env) land(t *testing.T, tx int64, agent, human string) {
	t.Helper()
	if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{ProjectID: e.proj.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent, Human: &human,
		Motive: "m", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) authorOf(t *testing.T, tx uint64) autoria.Cambio {
	t.Helper()
	c, err := autoria.DeCambio(e.ctx, e.q, e.proj.ID, tx)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e *env) wantAuthor(t *testing.T, tx uint64, who uuid.UUID, source string) {
	t.Helper()
	c := e.authorOf(t, tx)
	got := uuid.Nil
	if c.Autor != nil {
		got = *c.Autor
	}
	if got != who || c.Fuente != source {
		t.Errorf("@%d: autor %s por %q; quiero %s por %q", tx, got, c.Fuente, who, source)
	}
}

func TestSoloSeEnlazaConPrueba(t *testing.T) {
	e := newEnv(t)
	e.land(t, 1, "ana", "ana")
	e.wantAuthor(t, 1, uuid.Nil, "")

	// Lo que registra jighub, antes y después de indexar.
	if err := autoria.Registrar(e.ctx, e.q, e.proj.ID, 2, e.beto.ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	e.wantAuthor(t, 2, e.beto.ID, autoria.Jighub)
	e.land(t, 2, "ana", "")
	e.wantAuthor(t, 2, e.beto.ID, autoria.Jighub)
	if c := e.authorOf(t, 2); c.Unio == nil || *c.Unio != e.ana.ID {
		t.Errorf("quien unió @2: %+v", c)
	}

	// Una propuesta unida ya guarda las cuentas: no hace falta registrar nada.
	e.sql(t, `INSERT INTO proposals (project_id, number, title, state, base_tx, author_kind, author_id, author_name, merged_tx, merged_by_id)
		VALUES ($1, 1, 'x', 'merged', 0, 'agent', $2, 'robot', 3, $3)`, e.proj.ID, e.robot.ID, e.ana.ID)
	e.land(t, 3, "otro-nombre", "")
	e.wantAuthor(t, 3, e.robot.ID, autoria.Propuesta)
}

func TestVinculoExplicito(t *testing.T) {
	e := newEnv(t)
	e.land(t, 1, "claude-local/sub-2", "")
	e.land(t, 2, "git", "claude-local") // importado: el nombre no cuenta nunca
	e.land(t, 3, "otra-sesion", "Carmen")
	ana := autoria.Caller{Actor: authz.ActorOf(e.ana)}

	for name, tc := range map[string]struct {
		c      autoria.Caller
		n      string
		target uuid.UUID
	}{
		"quien no administra":     {autoria.Caller{Actor: authz.ActorOf(e.beto)}, "claude-local", e.beto.ID},
		"un agente":               {autoria.Caller{Actor: authz.ActorOf(e.robot)}, "claude-local", e.robot.ID},
		"con token":               {autoria.Caller{Actor: authz.ActorOf(e.ana).WithToken(authz.TokenScope{})}, "claude-local", e.ana.ID},
		"a otra persona":          {ana, "claude-local", e.beto.ID},
		"nombre de jig reservado": {ana, "git", e.ana.ID},
		"nombre inválido":         {ana, "a b", e.ana.ID},
	} {
		var ae *autoria.Error
		if err := e.svc.Link(e.ctx, tc.c, e.org.ID, tc.n, tc.target); !errors.As(err, &ae) {
			t.Errorf("%s debía rechazarse, dio %v", name, err)
		}
	}

	if err := e.svc.Link(e.ctx, ana, e.org.ID, "Claude-Local", e.robot.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Link(e.ctx, ana, e.org.ID, "carmen", e.ana.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Link(e.ctx, ana, e.org.ID, "carmen", e.robot.ID); err == nil {
		t.Error("un nombre ya vinculado no se pisa")
	}
	e.wantAuthor(t, 1, e.robot.ID, autoria.Nombre)
	e.wantAuthor(t, 2, uuid.Nil, "")
	e.wantAuthor(t, 3, e.ana.ID, autoria.Nombre)

	p, err := e.svc.Panel(e.ctx, e.ana)
	if err != nil || len(p.Orgs) != 1 || len(p.Vinculados) != 1 || len(p.Vinculados[0].Links) != 2 {
		t.Fatalf("panel: %+v %v", p, err)
	}
	if _, err := e.svc.Unlink(e.ctx, autoria.Caller{Actor: authz.ActorOf(e.beto)}, e.org.ID, []string{"carmen"}); err == nil {
		t.Error("quien no administra ni es la persona vinculada no quita el vínculo")
	}
	if _, err := e.svc.Unlink(e.ctx, ana, e.org.ID, []string{"claude-local"}); err != nil {
		t.Fatal(err)
	}
	e.wantAuthor(t, 1, uuid.Nil, "")
	var n int
	if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM audit_events WHERE action LIKE 'authorship.%'").Scan(&n); err != nil || n != 3 {
		t.Errorf("auditoría: %d %v", n, err)
	}
}

func TestTokenVerificadoYCambioDeNombre(t *testing.T) {
	e := newEnv(t)
	now := func() int64 { return time.Now().UnixMilli() }
	rec := func(tx uint64, agent, resp string, verified bool, at int64) jigd.Record {
		return jigd.Record{Tx: tx, Agent: agent, Kind: jigd.Kind{Type: "land"}, TimeUnixMs: at,
			Responsible: &jigd.Responsibility{Kind: "user", ID: resp, Verified: verified}}
	}
	observe := func(r jigd.Record) {
		t.Helper()
		e.land(t, int64(r.Tx), r.Agent, "")
		if err := autoria.Observar(e.ctx, e.q, e.proj.ID, r); err != nil {
			t.Fatal(err)
		}
	}
	anaID, before := "user:"+e.ana.ID.String(), now()
	observe(rec(1, "ana", anaID, true, before))
	observe(rec(2, "robot/sub", anaID, true, before))
	observe(rec(3, "ana", anaID, false, before))                     // declarado, sin verificar
	observe(rec(4, "ana", "user:"+e.beto.ID.String(), true, before)) // el responsable no es el de esa cuenta
	observe(rec(5, "git", anaID, true, before))
	e.wantAuthor(t, 1, e.ana.ID, autoria.Token)
	e.wantAuthor(t, 2, e.robot.ID, autoria.Token)
	for _, tx := range []uint64{3, 4, 5} {
		e.wantAuthor(t, tx, uuid.Nil, "")
	}

	// Ana cambia de nombre y otra persona toma el que dejó.
	time.Sleep(20 * time.Millisecond)
	e.sql(t, "UPDATE users SET handle = 'ana-ruiz' WHERE id = $1", e.ana.ID)
	other := e.user(t, "ana")
	time.Sleep(20 * time.Millisecond)

	e.wantAuthor(t, 1, e.ana.ID, autoria.Token) // no pierde lo suyo
	observe(rec(6, "ana", anaID, true, before)) // de antes del cambio, indexado después
	e.wantAuthor(t, 6, e.ana.ID, autoria.Token)
	observe(rec(7, "ana", "user:"+other.ID.String(), true, now()))
	e.wantAuthor(t, 7, other.ID, autoria.Token) // la nueva ana no hereda lo de antes, pero lo suyo es suyo
}

func TestCorreoVerificadoDeImportados(t *testing.T) {
	e := newEnv(t)
	for tx := int64(1); tx <= 3; tx++ {
		e.land(t, tx, "git", "Ana")
	}
	if err := autoria.RegistrarImportados(e.ctx, e.q, e.proj.ID, []int64{1, 2, 3}, []string{"Ana@Example.com", "sin@example.com", "beto@example.com"}); err != nil {
		t.Fatal(err)
	}
	identity := func(u store.User, email string, verified bool) {
		if _, err := e.q.CreateIdentity(e.ctx, store.CreateIdentityParams{UserID: u.ID, Provider: "google", Subject: u.Handle, Email: &email, EmailVerified: verified}); err != nil {
			t.Fatal(err)
		}
	}
	identity(e.ana, "ana@example.com", true)
	identity(e.beto, "beto@example.com", false)
	e.wantAuthor(t, 1, e.ana.ID, autoria.Correo)
	e.wantAuthor(t, 2, uuid.Nil, "")
	e.wantAuthor(t, 3, uuid.Nil, "")

	ana := autoria.Caller{Actor: authz.ActorOf(e.ana)}
	if err := e.svc.SetOwn(e.ctx, autoria.Caller{Actor: authz.ActorOf(e.beto)}, "ana@example.com", false); err == nil {
		t.Error("nadie toca un correo que no tiene verificado")
	}
	if err := e.svc.SetOwn(e.ctx, ana, "ana@example.com", false); err != nil {
		t.Fatal(err)
	}
	e.wantAuthor(t, 1, uuid.Nil, "")
	p, err := e.svc.Panel(e.ctx, e.ana)
	if err != nil || len(p.Emails) != 1 || !p.Emails[0].Disowned || p.Emails[0].Changes != 1 {
		t.Fatalf("correos: %+v %v", p.Emails, err)
	}
	if err := e.svc.SetOwn(e.ctx, ana, "ana@example.com", true); err != nil {
		t.Fatal(err)
	}
	e.wantAuthor(t, 1, e.ana.ID, autoria.Correo)
}
