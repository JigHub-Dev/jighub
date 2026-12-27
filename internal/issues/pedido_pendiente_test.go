package issues_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// Un pedido cerrado con un reparo abierto en un cambio puesto no está hecho, y las propuestas que dicen arreglarlo salen; las de
// un proyecto que no se lee, no, y a quien no es miembro le llegan tapadas.
func TestPedidoConReparoOPropuestaSinUnir(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	p2, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.proj.OrgID, Slug: "secreto", Name: "secreto", JigdProject: "secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	other := conv.Project{ID: p2.ID, OrgID: e.cp.OrgID, OrgSlug: e.cp.OrgSlug, Slug: "secreto"}
	for _, x := range []struct {
		p     conv.Project
		title string
	}{{e.cp, "Pedido"}, {other, "Parte reservada"}} {
		if _, err := e.svc.Create(ctx, x.p, ana, issues.CreateInput{Title: x.title}); err != nil {
			t.Fatal(err)
		}
	}
	all := sees(true, e.proj.ID, p2.ID)
	if err := e.svc.Relate(all, e.cp, 1, ana, issues.RelSubIssue, other, 1); err != nil {
		t.Fatal(err)
	}
	read := func(ctx context.Context) issues.Pedido { return e.pedido(t, ctx, 1) }
	root := func(x issues.Pedido) string {
		for _, task := range x.Tasks {
			if task.ProjectID == e.proj.ID && task.Number == 1 {
				return task.State + " " + task.Why
			}
		}
		return ""
	}
	listed := func(x issues.Pedido) (out []string) {
		for _, p := range x.Proposals {
			out = append(out, p.Project+"#"+strconv.Itoa(p.Number))
		}
		return out
	}

	// Sin entrar nada: la propuesta que dice arreglarlo es lo que se espera. Ni un borrador ni una mención de paso cuentan.
	token := "gh" + "p_" + strings.Repeat("Ab3dE7hJ9k", 4)[:36]
	e.propose(t, e.proj.ID, 10, e.bot, "fixes #1 con "+token, false)
	e.propose(t, e.proj.ID, 11, e.bot, "fixes #1 a medias", true)
	e.propose(t, e.proj.ID, 12, e.bot, "como en #1", false)
	e.propose(t, p2.ID, 13, e.ana, "Fixes #1", false)
	got := read(all)
	if !slices.Equal(listed(got), []string{"#10", "secreto#13"}) || got.Status() != issues.StepWaiting {
		t.Fatalf("propuestas: %v %s", listed(got), got.Status())
	}
	half := read(sees(true, e.proj.ID))
	if !slices.Equal(listed(half), []string{"#10"}) {
		t.Fatalf("de un proyecto que no se lee: %v", listed(half))
	}
	outside := read(tapado.ConFuera(sees(false, e.proj.ID), func(context.Context, uuid.UUID) bool { return true }))
	if title := outside.Proposals[0].Title; strings.Contains(title, token[4:20]) || !strings.Contains(title, "[clave tapada: ") {
		t.Fatalf("de fuera, sin tapar: %q", title)
	}

	// Con el cambio dentro y el pedido cerrado, un reparo abierto lo deja esperando.
	if _, err := e.pool.Exec(ctx, "UPDATE proposals SET state = 'closed', closed_at = now()"); err != nil {
		t.Fatal(err)
	}
	e.land(t, 1, "land", "fixes #1", "", nil)
	e.sync(t, 1)
	if err := e.svc.Close(all, other, 1, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if got = read(all); got.Status() != issues.StepDone || len(got.Proposals) != 0 || got.Concerned() {
		t.Fatalf("antes del reparo: %s %v", got.Status(), listed(got))
	}
	if _, err := e.pool.Exec(ctx, "INSERT INTO land_reviews (project_id, tx, state, reviewer_kind, reviewer_name, body) VALUES ($1, 1, 'concern', 'user', 'ana', 'falta')", e.proj.ID); err != nil {
		t.Fatal(err)
	}
	got = read(all)
	if got.Status() != issues.StepWaiting || !got.Changes[0].Concern || !got.Concerned() {
		t.Fatalf("con reparo: %s %+v", got.Status(), got.Changes)
	}
	if state := root(got); state != "waiting_person concern" {
		t.Fatalf("la tarea con reparo: %q %+v", state, got.Tasks)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE land_reviews SET resolved_at = now()"); err != nil {
		t.Fatal(err)
	}
	if got = read(all); got.Status() != issues.StepDone || got.Concerned() {
		t.Fatalf("resuelto: %s", got.Status())
	}
}
