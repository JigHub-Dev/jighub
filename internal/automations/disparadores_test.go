package automations_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/boards"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

func (e env) tags(t *testing.T, number int, name string) bool {
	t.Helper()
	return e.count(t, `SELECT count(*) FROM label_applications a JOIN labels l ON l.id = a.label_id
WHERE a.project_id = $1 AND a.subject_kind = 'issue' AND a.subject_key = $2::int::text AND l.name = $3`, e.p.ID, number, name) == 1
}

func TestEtiquetaAlAbrirYAlEntrarElArreglo(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.lab.Create(ctx, e.cp, false, labels.Input{Name: "por-ver", Color: "ededed"}); err != nil {
		t.Fatal(err)
	}
	old := e.issue(t, "de antes")
	e.create(t, automations.Input{Trigger: "opened", Action: "label", AddLabel: "fallo"})
	e.create(t, automations.Input{Trigger: "fixed", Action: "label", AddLabel: "por-ver"})
	n := e.issue(t, "nuevo")
	if _, err := e.pool.Exec(ctx, `INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, close_when, not_closed)
VALUES ($1, $1, $2, 7, 'fixes', 'verde', '')`, e.p.ID, n); err != nil {
		t.Fatal(err)
	}
	if got := e.run(t); got != 2 {
		t.Fatalf("acciones: %d", got)
	}
	if !e.tags(t, n, "fallo") || !e.tags(t, n, "por-ver") || e.tags(t, old, "fallo") {
		t.Fatal("etiquetas mal puestas")
	}
	if got := e.run(t); got != 0 {
		t.Fatalf("repitió: %d", got)
	}
}

// Dos reglas que se podrían perseguir: lo que etiqueta una regla no dispara a ninguna.
func TestUnaReglaNoDisparaOtra(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.lab.Create(ctx, e.cp, false, labels.Input{Name: "eco", Color: "ededed"}); err != nil {
		t.Fatal(err)
	}
	e.create(t, automations.Input{Trigger: "opened", Action: "label", AddLabel: "fallo"})
	e.create(t, automations.Input{Trigger: "labeled", Action: "label", Label: "fallo", AddLabel: "eco"})
	e.create(t, automations.Input{Trigger: "labeled", Action: "assign", Label: "fallo", Assignee: "ana"})
	n := e.issue(t, "uno")
	for range 3 {
		e.run(t)
	}
	if !e.tags(t, n, "fallo") || e.tags(t, n, "eco") || len(e.assignees(t, n)) != 0 {
		t.Fatalf("hubo cadena: eco %v, asignados %v", e.tags(t, n, "eco"), e.assignees(t, n))
	}
	// Puesta por una persona sí cuenta.
	m := e.issue(t, "dos")
	e.label(t, m)
	e.run(t)
	if !e.tags(t, m, "eco") || len(e.assignees(t, m)) != 1 {
		t.Fatal("la etiqueta puesta a mano no disparó")
	}
}

// Ni las reglas propias del tablero: lo que asigna una regla no aplica «al asignar».
func TestUnaReglaNoDisparaLasDelTablero(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	b, err := e.boards.Create(ctx, e.org.ID, e.actor, boards.BoardInput{Title: "Trabajo"})
	if err != nil {
		t.Fatal(err)
	}
	n := e.issue(t, "uno")
	item, err := e.boards.AddIssue(ctx, b, e.p.ID, n, e.actor)
	if err != nil {
		t.Fatal(err)
	}
	fields, err := e.boards.Fields(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fields {
		if f.Kind != boards.KindSelect || len(f.Options) == 0 {
			continue
		}
		if err := e.q.UpsertBoardRule(ctx, store.UpsertBoardRuleParams{BoardID: b.ID, Trigger: boards.TriggerAssigned, FieldID: f.ID,
			OptionID: f.Options[len(f.Options)-1].ID}); err != nil {
			t.Fatal(err)
		}
		e.create(t, automations.Input{Trigger: "labeled", Action: "assign", Label: "fallo", Assignee: "ana"})
		e.label(t, n)
		if got := e.run(t); got != 1 {
			t.Fatalf("acciones: %d", got)
		}
		if k := e.count(t, `SELECT count(*) FROM board_values WHERE item_id = $1 AND field_id = $2 AND updated_by = 'automatización'`, item, f.ID); k != 0 {
			t.Fatal("la regla del tablero se aplicó a lo que hizo una regla")
		}
		return
	}
	t.Fatal("el tablero nace con el campo Estado")
}

func TestEtiquetarPidePermisoYAlPerderloSeApagaYAvisa(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	in := automations.Input{Trigger: "opened", Action: "label", AddLabel: "fallo"}
	if _, err := e.svc.Create(ctx, authz.ActorOf(e.beto), e.cp, in); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("sin rol: %v", err)
	}
	e.create(t, in)
	// Queda otra persona que mantiene, para que haya a quien avisar.
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.beto.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.ana.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	i, err := e.iss.Create(ctx, e.cp, e.actor, issues.CreateInput{Title: "uno"})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.run(t); got != 0 || e.tags(t, i.Number, "fallo") {
		t.Fatalf("etiquetó sin permiso: %d", got)
	}
	e.run(t)
	if k := e.count(t, `SELECT count(*) FROM notifications WHERE kind = 'regla' AND user_id = $1`, e.beto.ID); k != 1 {
		t.Fatalf("avisos: %d", k)
	}
}
