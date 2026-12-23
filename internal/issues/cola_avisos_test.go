package issues_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Avisan de lo que vuelve a la cola a quien mantiene y a quien lo puso, sin repetir avisos y sin lo escrito.
func TestQueueNoticesWithoutFlooding(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	leo, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "leo", DisplayName: "Leo"})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Maintainers = func(context.Context, uuid.UUID) ([]uuid.UUID, error) { return []uuid.UUID{leo.ID}, nil }
	var exhausted []int
	e.svc.OnExhausted = func(_ context.Context, _ conv.Project, number int, _ string, _, _ int) {
		exhausted = append(exhausted, number)
	}
	e.queued(t, 2)

	count := func(user uuid.UUID, subject, state string) (rows, total int) {
		t.Helper()
		err := e.pool.QueryRow(ctx, `SELECT count(*), COALESCE(sum(count), 0) FROM notifications
			WHERE user_id = $1 AND kind = 'cola-agentes' AND subject = $2 AND state = $3 AND title NOT LIKE '%secreto%' AND body = ''`,
			user, subject, state).Scan(&rows, &total)
		if err != nil {
			t.Fatal(err)
		}
		return rows, total
	}
	// Dos sueltas: un solo aviso por persona.
	for _, agent := range []string{"uno", "dos"} {
		if e.take(t, agent) == nil {
			t.Fatal("no tomó")
		}
	}
	e.release(t, 1, "uno", "secreto", "secreto")
	e.release(t, 2, "dos", "secreto", "secreto")
	for _, u := range []uuid.UUID{e.ana.ID, leo.ID} {
		if rows, total := count(u, "cola", "nueva"); rows != 1 || total != 2 {
			t.Fatalf("movimiento: %d avisos, %d", rows, total)
		}
	}
	// El #1 agota sus intentos: aviso propio. Volver a ponerlo lo cierra.
	for _, agent := range []string{"tres", "cuatro"} {
		out := e.take(t, agent)
		if out == nil || out.Issue.Number != 1 {
			t.Fatalf("tomar: %+v", out)
		}
		e.release(t, 1, agent, "a", "b")
	}
	if rows, _ := count(leo.ID, "cola #1", "nueva"); rows != 1 {
		t.Fatalf("agotado: %d", rows)
	}
	if !slices.Equal(exhausted, []int{1}) {
		t.Fatalf("OnExhausted: %v", exhausted)
	}
	if err := e.svc.Enqueue(ctx, e.cp, 1, e.ana.ID, 0); err != nil {
		t.Fatal(err)
	}
	if rows, _ := count(leo.ID, "cola #1", "hecha"); rows != 1 {
		t.Fatalf("devuelto: %d", rows)
	}
	// Quien lo suelta desde la web no se avisa a sí misma.
	if e.take(t, "cinco") == nil {
		t.Fatal("no tomó")
	}
	_, before := count(e.ana.ID, "cola", "nueva")
	by := issues.Releaser{User: e.ana.ID, Person: true, Force: true}
	if err := e.svc.Release(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), by, "lo miro yo"); err != nil {
		t.Fatal(err)
	}
	if _, after := count(e.ana.ID, "cola", "nueva"); after != before {
		t.Fatalf("se avisó a quien lo soltó: %d -> %d", before, after)
	}
}

// OnQueueMove cuenta cada movimiento una vez: tomar, soltar, relevo, quitar y sacar de la cola.
func TestQueueMoves(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var moves []string
	e.svc.OnQueueMove = func(_ context.Context, _ conv.Project, m issues.QueueMove) {
		moves = append(moves, m.Kind+" "+m.Agent)
	}
	e.queued(t, 1)
	if e.take(t, "uno") == nil {
		t.Fatal("no tomó")
	}
	e.release(t, 1, "uno", "leerlo", "falta un dato")
	if e.take(t, "dos") == nil {
		t.Fatal("no tomó")
	}
	person := conv.User(e.ana.ID, "ana")
	relay := issues.Releaser{User: e.ana.ID, Agent: "dos", Tried: "la mitad", Remaining: "las pruebas"}
	if err := e.svc.Release(ctx, e.cp, 1, person, relay, "sin contexto"); err != nil {
		t.Fatal(err)
	}
	if e.take(t, "tres") == nil {
		t.Fatal("no tomó")
	}
	if err := e.svc.Release(ctx, e.cp, 1, person, issues.Releaser{User: e.ana.ID, Person: true, Force: true}, "lo miro yo"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Dequeue(ctx, e.cp, 1, person); err != nil {
		t.Fatal(err)
	}
	want := []string{"taken uno", "released uno", "taken dos", "relayed dos", "taken tres", "taken_back tres", "removed "}
	if !slices.Equal(moves, want) {
		t.Fatalf("movimientos: %q", moves)
	}
}

// Lo que nadie puede tomar se avisa una vez, y otra si vuelve a quedarse sin nadie.
func TestQueueUnmatchedIsToldOnce(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	var told []string
	e.svc.OnQueueMove = func(_ context.Context, _ conv.Project, m issues.QueueMove) {
		if m.Kind == issues.MoveUnmatched {
			told = append(told, fmt.Sprintf("%d %s", m.Number, m.Reason))
		}
	}
	e.queued(t, 1)
	sweep := func() {
		t.Helper()
		if err := e.svc.SweepQueue(ctx); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	if len(told) != 0 {
		t.Fatalf("recién puesto: %v", told)
	}
	now = now.Add(25 * time.Hour)
	sweep()
	now = now.Add(time.Hour)
	sweep()
	if !slices.Equal(told, []string{"1 nobody_asked"}) {
		t.Fatalf("avisado: %v", told)
	}
}

// El trabajo nuevo solo avisa a quien lo encendió y responde por un agente del proyecto, con un aviso por proyecto, y a
// OnQueued una vez por issue que entra.
func TestQueueNewWorkNotice(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	person := func(handle string) store.User {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetQueueNewNotice(ctx, store.SetQueueNewNoticeParams{UserID: u.ID, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	leo, mia := person("leo"), person("mia") // mia lo enciende, pero no tiene agentes
	var agent uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO users (handle, display_name, kind, responsible_user_id) VALUES ('leo-bot', 'Bot', 'agent', $1) RETURNING id`, leo.ID).Scan(&agent); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'reader')`, e.cp.OrgID, agent); err != nil {
		t.Fatal(err)
	}
	var added []issues.QueuedWork
	e.svc.OnQueued = func(_ context.Context, _ conv.Project, w issues.QueuedWork) { added = append(added, w) }

	e.queued(t, 2)
	if err := e.svc.Enqueue(ctx, e.cp, 1, e.ana.ID, 1); err != nil { // cambiar la prioridad no es trabajo nuevo
		t.Fatal(err)
	}
	if len(added) != 2 {
		t.Fatalf("OnQueued: %+v", added)
	}
	count := func(user uuid.UUID) (rows, total int) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, `SELECT count(*), COALESCE(sum(count), 0) FROM notifications
			WHERE user_id = $1 AND kind = 'cola-agentes' AND subject = 'cola-nueva' AND urgency = 'resumen' AND body = ''`, user).Scan(&rows, &total); err != nil {
			t.Fatal(err)
		}
		return rows, total
	}
	if rows, total := count(leo.ID); rows != 1 || total != 2 {
		t.Fatalf("leo: %d avisos, %d", rows, total)
	}
	for _, u := range []uuid.UUID{mia.ID, e.ana.ID} {
		if rows, _ := count(u); rows != 0 {
			t.Fatalf("aviso a quien no tocaba: %d", rows)
		}
	}
}
