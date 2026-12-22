package boards_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// loteEnv es un tablero con un issue en cada proyecto y un borrador, y ana como mantenedora de la organización.
func loteEnv(t *testing.T) (env, boards.Access, authz.Actor, []uuid.UUID) {
	t.Helper()
	e := setup(t)
	ctx := context.Background()
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: e.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	e.issue(t, e.cp, "Uno")
	e.issue(t, e.cp2, "Dos")
	ids := []uuid.UUID{e.add(t, e.p1, 1), e.add(t, e.p2, 1)}
	draft, err := e.svc.AddDraft(ctx, e.board, "Una idea", "", e.actor)
	if err != nil {
		t.Fatal(err)
	}
	return e, boards.Access{Authz: authz.New(e.q)}, authz.ActorOf(e.ana), append(ids, draft)
}

func TestBulkEdit(t *testing.T) {
	e, acc, ana, ids := loteEnv(t)
	ctx := context.Background()
	run := func(who authz.Actor, c boards.BulkChange) boards.BulkOutcome {
		t.Helper()
		out, err := e.svc.BulkEdit(ctx, e.board, acc, who, e.actor, ids, c)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		return out
	}
	expect := func(name string, o boards.BulkOutcome, done, same, failed int) {
		t.Helper()
		if o.Done != done || o.Same != same || len(o.Failed) != failed {
			t.Fatalf("%s: %+v (%s)", name, o, o.Summary())
		}
	}

	// Un campo del tablero vale también para los borradores; un valor que no sirve no toca nada.
	f := e.status(t, e.load(t))
	expect("campo", run(ana, boards.BulkChange{Do: boards.BulkField, Field: "Estado", Value: "En curso"}), 3, 0, 0)
	for _, it := range e.load(t).Items {
		if got := optName(f, it); got != "En curso" {
			t.Fatalf("%s quedó en %q", it.Ref(), got)
		}
	}
	if _, err := e.svc.BulkEdit(ctx, e.board, acc, ana, e.actor, ids, boards.BulkChange{Do: boards.BulkField, Field: "Estado", Value: "Nada"}); !errors.Is(err, boards.ErrOption) {
		t.Fatalf("opción que no existe: %v", err)
	}

	// Etiqueta e hito son de cada proyecto: donde no existen se dice. La etiqueta no puede llamarse como una de fábrica
	// («urgente»): esas las hereda todo proyecto de la organización.
	l := labels.New(e.q, conv.New(e.pool, e.q))
	if _, err := l.Create(ctx, e.cp, false, labels.Input{Name: "bloquea", Color: "ff0000"}); err != nil {
		t.Fatal(err)
	}
	out := run(ana, boards.BulkChange{Do: boards.BulkLabel, Value: "Bloquea"})
	expect("etiqueta", out, 1, 0, 2)
	if s := out.Summary(); !strings.Contains(s, "jighub#1") || !strings.Contains(s, "borrador") || !strings.Contains(s, "Una idea") {
		t.Fatalf("resumen: %s", s)
	}
	if _, err := e.iss.CreateMilestone(ctx, e.cp, e.actor, issues.MilestoneInput{Title: "v1"}); err != nil {
		t.Fatal(err)
	}
	expect("hito", run(ana, boards.BulkChange{Do: boards.BulkMilestone, Value: "v1"}), 1, 0, 2)
	expect("hito otra vez", run(ana, boards.BulkChange{Do: boards.BulkMilestone, Value: "v1"}), 0, 1, 2)
	expect("quitar hito", run(ana, boards.BulkChange{Do: boards.BulkNoMilestone}), 1, 1, 1)

	expect("asignar", run(ana, boards.BulkChange{Do: boards.BulkAssign, Value: "@ana"}), 2, 0, 1)
	expect("asignar otra vez", run(ana, boards.BulkChange{Do: boards.BulkAssign, Value: "ana"}), 0, 2, 1)
	expect("columna", run(ana, boards.BulkChange{Do: boards.BulkStatus, Value: "review"}), 2, 0, 1)

	// Sin project.land no se toca ningún issue, aunque se pueda cambiar el tablero.
	noLand := ana.WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.OrgRead: true, authz.OrgProjectCreate: true}})
	expect("sin permiso", run(noLand, boards.BulkChange{Do: boards.BulkClose}), 0, 0, 3)
	// Lo que no se ve ni se cambia ni se cuenta ni se nombra.
	onlyP1 := ana.WithToken(authz.TokenScope{ProjectIDs: map[uuid.UUID]bool{e.p1.ID: true},
		Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true, authz.OrgRead: true, authz.OrgProjectCreate: true}})
	out = run(onlyP1, boards.BulkChange{Do: boards.BulkClose})
	expect("solo un proyecto", out, 1, 0, 1)
	if s := out.Summary(); strings.Contains(s, "jighub#") {
		t.Fatalf("nombra lo oculto: %s", s)
	}
	if i, err := e.iss.Get(ctx, e.cp2, 1); err != nil || !i.Open() {
		t.Fatalf("el oculto se tocó: %+v %v", i, err)
	}

	// Cerrado: no cambia de columna; cerrar lo ya cerrado no es un fallo.
	expect("cerrar", run(ana, boards.BulkChange{Do: boards.BulkClose}), 1, 1, 1)
	expect("columna de cerrados", run(ana, boards.BulkChange{Do: boards.BulkStatus, Value: "doing"}), 0, 0, 3)

	if _, err := e.pool.Exec(ctx, `UPDATE projects SET archived_at = now() WHERE id = $1`, e.p2.ID); err != nil {
		t.Fatal(err)
	}
	expect("archivado", run(ana, boards.BulkChange{Do: boards.BulkReopen}), 1, 0, 2)

	for _, c := range []struct {
		ids  []uuid.UUID
		do   boards.BulkChange
		want error
	}{
		{nil, boards.BulkChange{Do: boards.BulkClose}, boards.ErrBulkNone},
		{make([]uuid.UUID, 0), boards.BulkChange{Do: boards.BulkClose}, boards.ErrBulkNone},
		{ids, boards.BulkChange{Do: "borrar"}, boards.ErrBulkAction},
		{ids, boards.BulkChange{Do: boards.BulkAssign, Value: " @ "}, boards.ErrBulkValue},
		{ids, boards.BulkChange{Do: boards.BulkStatus, Value: "hecho"}, issues.ErrStatus},
	} {
		if _, err := e.svc.BulkEdit(ctx, e.board, acc, ana, e.actor, c.ids, c.do); !errors.Is(err, c.want) {
			t.Fatalf("%+v: %v", c.do, err)
		}
	}
	closed, err := e.svc.SetClosed(ctx, e.board, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.BulkEdit(ctx, closed, acc, ana, e.actor, ids, boards.BulkChange{Do: boards.BulkClose}); !errors.Is(err, boards.ErrClosed) {
		t.Fatalf("tablero cerrado: %v", err)
	}
}

// La regla «al asignar» mueve el ítem de un issue abierto; la de un cerrado se queda donde está.
func TestRuleAssigned(t *testing.T) {
	e, _, _, _ := loteEnv(t)
	ctx := context.Background()
	f := e.status(t, e.load(t))
	doing := uuid.Nil
	for _, o := range f.Options {
		if o.Name == "En curso" {
			doing = o.ID
		}
	}
	if err := e.svc.SetRule(ctx, e.board, boards.TriggerAssigned, f.ID, doing); err != nil {
		t.Fatal(err)
	}
	col := func(project string) string {
		t.Helper()
		for _, it := range e.load(t).Items {
			if it.ProjectSlug == project {
				return optName(f, it)
			}
		}
		return ""
	}
	if err := e.iss.Assign(ctx, e.cp, 1, e.actor, "ana"); err != nil {
		t.Fatal(err)
	}
	if got := col("acuario"); got != "En curso" {
		t.Fatalf("al asignar quedó en %q", got)
	}
	if err := e.iss.Close(ctx, e.cp2, 1, e.actor, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.iss.Assign(ctx, e.cp2, 1, e.actor, "ana"); err != nil {
		t.Fatal(err)
	}
	if got := col("jighub"); got != "Hecho" {
		t.Fatalf("un cerrado asignado quedó en %q", got)
	}
}
