package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Quitar una dependencia afloja una protección: la que puso quien puede unir no la quita quien propuso, un agente solo quita
// la que puso él, y la que no consta quién puso cuenta como de una persona que puede unir.
func TestQuitarDependenciaProtegida(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &carmen.ID})
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, q, p, bot, "maintainer")
	other, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "otrobot", DisplayName: "otrobot", ResponsibleUserID: &carmen.ID})
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, q, p, other, "maintainer")
	first, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Otra", Files: []proposals.FileInput{text("main.go", "package main\n\n// dos\n")}})
	if err != nil {
		t.Fatal(err)
	}
	n, on := second.Number, first.Number
	add := func(u store.User) {
		t.Helper()
		if err := svc.AddDependency(ctx, p, u, n, on); err != nil {
			t.Fatal(err)
		}
	}
	kept := func(u store.User, why string) {
		t.Helper()
		if err := svc.RemoveDependency(ctx, p, u, n, on); !proposals.IsUserError(err) {
			t.Fatalf("%s: se quitó (%v)", why, err)
		}
		if deps, err := svc.Dependencies(ctx, second); err != nil || len(deps.DependsOn) != 1 {
			t.Fatalf("%s: ya no está: %+v %v", why, deps, err)
		}
	}
	remove := func(u store.User, why string) {
		t.Helper()
		if err := svc.RemoveDependency(ctx, p, u, n, on); err != nil {
			t.Fatalf("%s: %v", why, err)
		}
	}
	stillBlocked := func() {
		t.Helper()
		before := len(fj.lands)
		if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, n, revOf(ctx, svc, p, n)); !proposals.IsUserError(err) || len(fj.lands) != before {
			t.Fatalf("se unió o llegó a jig: %v", err)
		}
	}

	add(carmen)
	kept(ana, "quien propuso, la de quien puede unir")
	add(ana) // repetirla no la afloja
	kept(ana, "tras repetirla")
	kept(bot, "un agente con permiso, la de una persona")
	stillBlocked()
	remove(carmen, "quien puede unir")

	add(ana) // la de quien no puede unir: la quita ella, pero un agente no
	kept(bot, "un agente, la de una persona sin permiso de unir")
	remove(ana, "la suya")

	add(ana)
	add(carmen) // repetirla quien puede unir la protege
	kept(ana, "protegida al repetirla")
	remove(carmen, "quien puede unir")

	add(bot)
	kept(ana, "la de un agente con permiso de unir")
	kept(other, "otro agente, la que puso un agente")
	add(bot) // repetirla él no deja de hacerla suya
	remove(bot, "el agente, la suya")

	add(bot)
	add(other) // repetirla otro agente la deja para una persona
	kept(bot, "el que la puso, tras repetirla otro")
	kept(other, "el que la repitió")
	remove(carmen, "quien puede unir")

	add(bot)
	add(ana) // y repetirla una persona, también
	kept(bot, "el que la puso, tras repetirla una persona")
	remove(carmen, "quien puede unir")

	// Sin constar quién la puso (las de antes de apuntarlo).
	if _, err := pool.Exec(ctx, `UPDATE proposals SET depends_on = ARRAY[$2::int], depends_free = '{}', depends_agent_by = '{}' WHERE id = $1`, second.ID, on); err != nil {
		t.Fatal(err)
	}
	kept(ana, "sin autor conocido, quien propuso")
	kept(bot, "sin autor conocido, un agente")
	stillBlocked()
	remove(carmen, "sin autor conocido, quien puede unir")
}
