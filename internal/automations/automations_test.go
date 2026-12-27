package automations_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

type env struct {
	pool  *pgxpool.Pool
	q     *store.Queries
	iss   *issues.Service
	lab   *labels.Service
	svc   *automations.Service
	org   store.Organization
	p     store.Project
	cp    conv.Project
	ana   store.User // mantiene la organización
	beto  store.User // sin rol
	actor conv.Actor
	bug   labels.Label
}

func setup(t *testing.T) env {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	must(err)
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "acuario", Name: "acuario", JigdProject: "acuario", Visibility: "internal"})
	must(err)
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "acuario"}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	must(err)
	beto, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	must(err)
	must(q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "maintainer"}))
	c := conv.New(pool, q)
	// Como en la web: sin esto, issues da por participante a cualquier cuenta.
	c.Member = func(_ context.Context, user, _ uuid.UUID) bool { return user == ana.ID }
	lab := labels.New(q, c)
	iss := issues.New(pool, q, c, lab)
	bug, err := lab.Create(ctx, cp, false, labels.Input{Name: "fallo", Color: "d73a4a"})
	must(err)
	return env{pool: pool, q: q, iss: iss, lab: lab, svc: automations.New(pool, q, authz.New(q), iss, lab, c),
		org: org, p: p, cp: cp, ana: ana, beto: beto, actor: conv.User(ana.ID, "ana"), bug: bug}
}

func (e env) issue(t *testing.T, title string) int {
	t.Helper()
	i, err := e.iss.Create(context.Background(), e.cp, e.actor, issues.CreateInput{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return i.Number
}

func (e env) label(t *testing.T, number int) {
	t.Helper()
	if _, err := e.lab.Apply(context.Background(), issues.Subject(e.cp, number), e.bug.ID, e.actor); err != nil {
		t.Fatal(err)
	}
}

func (e env) create(t *testing.T, in automations.Input) automations.Rule {
	t.Helper()
	r, err := e.svc.Create(context.Background(), authz.ActorOf(e.ana), e.cp, in)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// run hace una pasada como si las reglas llevaran rato sin mirarse.
func (e env) run(t *testing.T) int {
	t.Helper()
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE automation_rules SET checked_at = NULL, scanned_at = NULL`); err != nil {
		t.Fatal(err)
	}
	n, err := e.svc.RunDue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (e env) stale(t *testing.T, number, days int) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET updated_at = now() - make_interval(days => $3::int) + make_interval(secs => $2::int)
WHERE project_id = $1 AND number = $2::int`, e.p.ID, number, days); err != nil {
		t.Fatal(err)
	}
}

func (e env) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e env) assignees(t *testing.T, number int) []issues.Assignee {
	t.Helper()
	i, err := e.iss.Load(context.Background(), e.cp, number)
	if err != nil {
		t.Fatal(err)
	}
	return i.Assignees
}

func TestAsignaAlEtiquetarSoloLoNuevoYUnaVez(t *testing.T) {
	e := setup(t)
	old := e.issue(t, "de antes")
	e.label(t, old)
	in := automations.Input{Trigger: "labeled", Action: "assign", Label: "fallo", Assignee: "ana"}
	pre, err := e.svc.Preview(context.Background(), authz.ActorOf(e.ana), e.cp, in)
	if err != nil || pre.Total != 1 {
		t.Fatalf("vista previa: %+v, %v", pre, err)
	}
	e.create(t, in)
	n := e.issue(t, "nuevo")
	e.label(t, n)
	if got := e.run(t); got != 1 {
		t.Fatalf("acciones: %d", got)
	}
	if len(e.assignees(t, n)) != 1 || len(e.assignees(t, old)) != 0 {
		t.Fatalf("asignados: nuevo %v, anterior %v", e.assignees(t, n), e.assignees(t, old))
	}
	// Quitar la asignación no hace que la regla insista por la misma etiqueta puesta.
	if err := e.iss.Unassign(context.Background(), e.cp, n, e.actor, "ana"); err != nil {
		t.Fatal(err)
	}
	if got := e.run(t); got != 0 {
		t.Fatalf("repitió: %d", got)
	}
}

func TestSoloQuienMantieneYSeApagaAlPerderElPermiso(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	in := automations.Input{Trigger: "labeled", Action: "assign", Label: "fallo", Assignee: "ana"}
	if _, err := e.svc.Create(ctx, authz.ActorOf(e.beto), e.cp, in); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("sin rol: %v", err)
	}
	r := e.create(t, in)
	if err := e.svc.Delete(ctx, authz.ActorOf(e.beto), e.cp, r.ID); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("borrar sin rol: %v", err)
	}
	n := e.issue(t, "uno")
	e.label(t, n)
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.ana.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if got := e.run(t); got != 0 || len(e.assignees(t, n)) != 0 {
		t.Fatalf("actuó sin permiso: %d", got)
	}
	if k := e.count(t, `SELECT count(*) FROM audit_events WHERE action = 'automation.disabled' AND actor_kind = 'system'`); k != 1 {
		t.Fatalf("auditoría del apagado: %d", k)
	}
	if off := e.count(t, `SELECT count(*) FROM automation_rules WHERE NOT enabled AND disabled_reason = 'permiso'`); off != 1 {
		t.Fatalf("no se apagó")
	}
}

func TestAsignarAUnaCuentaAjenaNoSeGuarda(t *testing.T) {
	e := setup(t)
	_, err := e.svc.Create(context.Background(), authz.ActorOf(e.ana), e.cp, automations.Input{Trigger: "labeled", Action: "assign", Label: "fallo", Assignee: "beto"})
	if !errors.Is(err, issues.ErrAssignee) {
		t.Fatalf("err: %v", err)
	}
	_, err = e.svc.Create(context.Background(), authz.ActorOf(e.ana), e.cp, automations.Input{Trigger: "closed", Action: "notify"})
	if !errors.Is(err, automations.ErrPair) {
		t.Fatalf("pareja: %v", err)
	}
}

func TestParadoAvisaUnaVezPorParada(t *testing.T) {
	e := setup(t)
	n := e.issue(t, "quieto")
	e.stale(t, n, 10)
	e.issue(t, "reciente")
	e.create(t, automations.Input{Trigger: "stale", Action: "notify", Days: 7})
	if got := e.run(t); got != 1 {
		t.Fatalf("acciones: %d", got)
	}
	if got := e.run(t); got != 0 {
		t.Fatalf("repitió: %d", got)
	}
	if k := e.count(t, `SELECT count(*) FROM conv_notices WHERE kind = 'stale' AND recipient_user_id = $1`, e.ana.ID); k != 1 {
		t.Fatalf("avisos: %d", k)
	}
}

func TestTopePorHoraDejaEsperando(t *testing.T) {
	e := setup(t)
	for i := range automations.RuleHourly + 5 {
		e.stale(t, e.issue(t, fmt.Sprint("quieto ", i)), 10)
	}
	e.create(t, automations.Input{Trigger: "stale", Action: "notify", Days: 7})
	if a, b, c := e.run(t), e.run(t), e.run(t); a != 20 || b != 10 || c != 0 {
		t.Fatalf("pasadas: %d, %d, %d", a, b, c)
	}
	if k := e.count(t, `SELECT count(*) FROM automation_rules WHERE throttled_at IS NOT NULL`); k != 1 {
		t.Fatalf("no quedó anotado el tope")
	}
	// Pasada la hora, salen los que esperaban.
	if _, err := e.pool.Exec(context.Background(), `UPDATE automation_runs SET at = at - interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	if got := e.run(t); got != 5 {
		t.Fatalf("los que esperaban: %d", got)
	}
}

// Una regla que movía o archivaba en un tablero sigue guardada, pero no se enseña, no actúa, no se enciende ni ocupa sitio.
func TestUnaReglaDeUnaAccionRetiradaNoExiste(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var id uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO automation_rules (project_id, trigger, action, enabled, disabled_reason, created_by)
VALUES ($1, 'closed', 'archive', false, 'retirada', $2) RETURNING id`, e.p.ID, e.ana.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	ana := authz.ActorOf(e.ana)
	if list, err := e.svc.List(ctx, ana, e.cp); err != nil || len(list) != 0 {
		t.Fatalf("se enseña: %v, %v", list, err)
	}
	if _, err := e.svc.SetEnabled(ctx, ana, e.cp, id, true); !errors.Is(err, automations.ErrNotFound) {
		t.Fatalf("se deja encender: %v", err)
	}
	for range automations.MaxRules {
		e.create(t, automations.Input{Trigger: "stale", Action: "notify", Days: 7})
	}
	if _, err := e.svc.Create(ctx, ana, e.cp, automations.Input{Trigger: "closed", Action: "archive"}); !errors.Is(err, automations.ErrPair) {
		t.Fatalf("se deja crear: %v", err)
	}
}

// Lo guardado en la papelera con las columnas de antes todavía vuelve; una regla de una acción retirada, no.
func TestRestaurarUnaReglaGuardadaConLasColumnasDeAntes(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	scope := papelera.Scope{Org: e.org.ID, Project: e.p.ID}
	for _, c := range []struct {
		trigger, action string
		want            error
	}{{"closed", "label", nil}, {"closed", "archive", papelera.ErrGone}} {
		r := e.create(t, automations.Input{Trigger: "stale", Action: "notify", Days: 7})
		what := papelera.What{Kind: papelera.AutomationRule, ID: r.ID, Org: e.org.ID, Project: e.p.ID, Always: true}
		if err := papelera.Delete(ctx, e.pool, authz.ActorOf(e.ana), what, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `DELETE FROM automation_rules WHERE id = $1`, r.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		var entry uuid.UUID
		if err := e.pool.QueryRow(ctx, `UPDATE trash_entries SET data = jsonb_set(data, '{rows,automation_rules,0}',
data->'rows'->'automation_rules'->0 || jsonb_build_object('board_id', NULL, 'field_id', NULL, 'option_id', NULL,
'trigger', $1::text, 'action', $2::text, 'stale_days', NULL))
WHERE data->'rows'->'automation_rules'->0->>'id' = $3 RETURNING id`, c.trigger, c.action, r.ID.String()).Scan(&entry); err != nil {
			t.Fatal(err)
		}
		if _, err := papelera.Restore(ctx, e.pool, scope, entry); !errors.Is(err, c.want) {
			t.Fatalf("%s: %v, se esperaba %v", c.action, err, c.want)
		}
	}
}
