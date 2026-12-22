package accounts_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// brokenSink no consigue cerrar `broken` mientras `down`.
type brokenSink struct {
	broken string
	down   bool
	closed map[string]bool
}

func (b *brokenSink) SetPublic(_ context.Context, _, project string, public bool) error {
	if !public && project == b.broken && b.down {
		return errors.New("jigd caído")
	}
	b.closed[project] = !public
	return nil
}

// Cerrar no se rechaza: con jig sin contestar, jighub queda cerrado entero, lo que falta queda pendiente y se aplica al volver.
func TestSuspenderConJigCaidoCierraTodoYDejaPendiente(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &brokenSink{closed: map[string]bool{}}
	e.svc.Sink = sink
	org, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "suya", "Suya", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), org, e.outsider.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(e.outsider), org, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.admin), org, e.admin.ID); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"uno", "dos", "tres"} {
		if _, err := e.svc.CreateProject(ctx, e.alta(e.outsider), org, name, name, "", name, authz.VisPublic); err != nil {
			t.Fatal(err)
		}
	}

	bot, err := e.svc.CreateAgent(ctx, e.caller(e.outsider), accounts.AgentInput{Handle: "bot-suyo"})
	if err != nil {
		t.Fatal(err)
	}

	sink.broken, sink.down = "uno", true
	if _, err := e.svc.Suspend(ctx, e.caller(e.admin), e.outsider.Handle, "abuso"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"uno", "dos", "tres"} {
		var v string
		if err := e.pool.QueryRow(ctx, `SELECT visibility FROM projects WHERE org_id = $1 AND slug = $2`, org.ID, name).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if v != authz.VisPrivate {
			t.Errorf("%s debía quedar privado en jighub: %s", name, v)
		}
	}
	if !e.svc.ClosePending(ctx, "uno") || e.svc.ClosePending(ctx, "dos") {
		t.Fatal("solo `uno` queda pendiente de cerrar")
	}
	if left, err := e.svc.RetryPendingCloses(ctx); left != 1 || err == nil {
		t.Fatalf("con jig caído sigue pendiente: %d %v", left, err)
	}
	sink.down = false
	if left, err := e.svc.RetryPendingCloses(ctx); left != 0 || err != nil {
		t.Fatalf("al volver jig: %d %v", left, err)
	}
	if !sink.closed["uno"] || e.svc.ClosePending(ctx, "uno") {
		t.Fatal("uno debía quedar cerrado en jig y sin pendiente")
	}

	// La cuenta se marca desactivada en la misma transacción que corta: levantar la suspensión debe seguir sabiendo que estaba activa.
	if _, err := e.svc.Unsuspend(ctx, e.caller(e.admin), e.outsider.Handle); err != nil {
		t.Fatal(err)
	}
	var off int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE id = ANY($1) AND disabled_at IS NOT NULL`,
		[]uuid.UUID{e.outsider.ID, bot.ID}).Scan(&off); err != nil {
		t.Fatal(err)
	}
	if off != 0 {
		t.Fatalf("al levantar la suspensión, persona y agente vuelven activos: %d siguen desactivados", off)
	}
}

// La desactivan mientras la suspensión espera su cerrojo: levantar la suspensión no la reactiva.
func TestSuspensionRecuerdaLaDesactivacionQueLlegoAntesDelCerrojo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hold, pid := e.retiene(t, "SELECT pg_advisory_xact_lock_shared(hashtextextended('jighub:acceso:' || current_schema() || ':' || $1::text, 0))", e.reader.ID.String())
	suspended := make(chan error, 1)
	go func() {
		_, err := e.svc.Suspend(ctx, e.caller(e.admin), e.reader.Handle, "prueba")
		suspended <- err
	}()
	e.bloqueada(t, pid, "suspender")
	if _, err := e.pool.Exec(ctx, "UPDATE users SET disabled_at = now() WHERE id = $1", e.reader.ID); err != nil {
		t.Fatal(err)
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-suspended; err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Unsuspend(ctx, e.caller(e.admin), e.reader.Handle); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT count(*) FROM users WHERE id = $1 AND disabled_at IS NOT NULL", e.reader.ID); n != 1 {
		t.Error("levantar la suspensión reactivó una cuenta que ya estaba desactivada")
	}
}
