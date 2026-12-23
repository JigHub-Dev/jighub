package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Bloquear una cuenta y poner un proyecto en cuarentena dejan su trabajo en la cola en la misma transacción.
func TestQuitarAccesoEncola(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	count := func(kind string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = $1 AND queue = $2`, kind, QueueRevoke).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count("jigd_revoke")
	if err := q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: ana.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if n := count("jigd_revoke"); n <= before {
		t.Errorf("bloquear la cuenta no encoló nada: %d", n)
	}
	// Entrar y salir de la cuarentena encola las dos veces; tocar otra cosa, no.
	for _, sql := range []string{
		`UPDATE projects SET quarantined_at = now() WHERE id = $1`,
		`UPDATE projects SET quarantined_at = now() WHERE id = $1`,
		`UPDATE projects SET quarantined_at = NULL WHERE id = $1`,
	} {
		if _, err := pool.Exec(ctx, sql, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if n := count("jigd_quarantine"); n != 2 {
		t.Errorf("trabajos de cuarentena: %d", n)
	}
}

// Un rol suelto de una persona no apunta ningún corte; el de un agente, sí; sacar de la organización, siempre.
func TestCortarSoloDondeToca(t *testing.T) {
	ctx := rls.Maintenance(context.Background(), "prueba")
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	var bot uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (handle, display_name, kind, responsible_user_id) VALUES ('bot', 'bot', 'agent', $1) RETURNING id`, ana.ID).Scan(&bot); err != nil {
		t.Fatal(err)
	}
	run := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	cuts := func(sub string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM jigd_cortes WHERE sub = $1`, sub).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, id := range []uuid.UUID{ana.ID, bot} {
		run(`INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'reader')`, org.ID, id)
	}
	person, agent := cuts("ana"), cuts("bot")
	run(`UPDATE org_members SET role = 'maintainer' WHERE user_id = $1`, ana.ID)
	if got := cuts("ana"); got != person {
		t.Errorf("cambiar el rol de una persona cortó su cuenta: %d apuntes más", got-person)
	}
	run(`UPDATE org_members SET role = 'maintainer' WHERE user_id = $1`, bot)
	if cuts("bot") == agent {
		t.Error("cambiar el rol de un agente no lo cortó")
	}
	// ana respalda a un agente de la organización: rebajarla lo corta a él.
	var ci uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (handle, display_name, kind, responsible_org_id) VALUES ('ci', 'ci', 'agent', $1) RETURNING id`, org.ID).Scan(&ci); err != nil {
		t.Fatal(err)
	}
	run(`INSERT INTO api_tokens (user_id, created_by, name, prefix, token_hash, permissions, expires_at) VALUES ($1, $2, 'ci', 'ci', '\\x01', '{project.read}', now() + interval '1 day')`, ci, ana.ID)
	backed := cuts("ci")
	run(`UPDATE org_members SET role = 'reader' WHERE user_id = $1`, ana.ID)
	if cuts("ci") == backed {
		t.Error("rebajar a quien respalda al agente de la organización no lo cortó")
	}
	if _, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	var review int
	run(`INSERT INTO org_rules (org_id, require_review) VALUES ($1, true)`, org.ID)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM jigd_cortes WHERE jigd = 'app' AND todos`).Scan(&review); err != nil || review != 1 {
		t.Errorf("exigir revisión: %d apuntes, %v", review, err)
	}
	run(`DELETE FROM org_members WHERE user_id = $1`, ana.ID)
	if cuts("ana") == person {
		t.Error("sacar a una persona de la organización no la cortó")
	}
}
