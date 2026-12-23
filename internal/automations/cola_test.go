package automations_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Solo entra en la cola lo que etiquetó una persona que puede ordenarla; un agente no crea la regla ni mete trabajo etiquetando.
func TestReglaALaCola(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	in := automations.Input{Trigger: "labeled", Action: "queue", Label: "fallo", Priority: "alta"}
	bot := authz.ActorOf(e.ana)
	bot.Kind = "agent"
	if _, err := e.svc.Create(ctx, bot, e.cp, in); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("un agente la creó: %v", err)
	}
	e.create(t, in)
	byPerson, byAgent := e.issue(t, "de ana"), e.issue(t, "del bot")
	e.label(t, byPerson)
	if _, err := e.lab.Apply(ctx, issues.Subject(e.cp, byAgent), e.bug.ID, conv.Agent("bot")); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	var queued []int
	if err := e.pool.QueryRow(ctx, `SELECT coalesce(array_agg(i.number ORDER BY i.number), '{}') FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = $1 AND q.priority = 1`, e.p.ID).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if len(queued) != 1 || queued[0] != byPerson {
		t.Fatalf("en la cola: %v, se esperaba solo #%d", queued, byPerson)
	}
}

// La regla de plazo pone fecha a lo que no la tiene y respeta la que puso una persona.
func TestReglaDePlazo(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.create(t, automations.Input{Trigger: "opened", Action: "due", Days: 2})
	free, dated := e.issue(t, "sin fecha"), e.issue(t, "con fecha")
	if _, err := e.pool.Exec(ctx, `UPDATE issues SET due_on = '2030-01-02' WHERE project_id = $1 AND number = $2`, e.p.ID, dated); err != nil {
		t.Fatal(err)
	}
	if got := e.run(t); got != 1 {
		t.Fatalf("acciones: %d", got)
	}
	var due, kept string
	if err := e.pool.QueryRow(ctx, `SELECT coalesce((SELECT due_on::text FROM issues WHERE project_id = $1 AND number = $2), ''),
    coalesce((SELECT due_on::text FROM issues WHERE project_id = $1 AND number = $3), '')`, e.p.ID, free, dated).Scan(&due, &kept); err != nil {
		t.Fatal(err)
	}
	if due == "" || kept != "2030-01-02" {
		t.Fatalf("fechas: %q %q", due, kept)
	}
}

// «Soltar lo parado» quita a los agentes y deja a las personas.
func TestReglaSoltar(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	n := e.issue(t, "parado")
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot", DisplayName: "Bot", ResponsibleUserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.p.ID, UserID: &bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ana", "bot"} {
		if err := e.iss.Assign(ctx, e.cp, n, e.actor, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.pool.Exec(ctx, `UPDATE issues SET updated_at = now() - interval '5 days' WHERE project_id = $1`, e.p.ID); err != nil {
		t.Fatal(err)
	}
	e.create(t, automations.Input{Trigger: "stale", Action: "unassign", Days: 2})
	e.run(t)
	if got := e.assignees(t, n); len(got) != 1 {
		t.Fatalf("asignados: %v", got)
	}
}
