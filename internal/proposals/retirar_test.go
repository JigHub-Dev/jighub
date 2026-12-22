package proposals_test

import (
	"context"
	"testing"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Quién retira lo que espera al unir una propuesta: su autora aunque no pueda escribir; los demás que no pueden aprobarla, solo
// si escriben. Nunca un tercero, un token, un agente ni quien ya no ve el proyecto.
func TestRetiraQuienNoPuedeAprobarYEscribe(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	user := func(handle, role string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		setRole(t, q, p, u, role)
		return u
	}
	setRole(t, q, p, carmen, "maintainer")
	mara, luis := user("mara", "contributor"), user("luis", "maintainer")
	eva, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "eva"})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := svc.Create(ctx, p, ana, readme("zona"))
	if err != nil {
		t.Fatal(err)
	}
	if pr, err = svc.ApplySuggestion(ctx, p, mara, pr.Number, pr.Rev, proposals.Suggestion{Path: "README.md", At: uint64(pr.Rev), Line: 2, Original: "zona", Lines: []string{"mejor"}, By: "mara"}); err != nil {
		t.Fatal(err)
	}
	fj.holdBy = "A1"
	if res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); err != nil || !res.Pending {
		t.Fatalf("unir con zona: %+v %v", res, err)
	}
	// Como la da jig: quien unió consta como agente y responsable; la autora, como autora.
	held := jigd.Approval{ID: "A1", State: "pending", Agent: "carmen", Author: "ana", Responsible: &jigd.ApprovalParty{ID: "user:" + carmen.ID.String()}}
	rule := approvals.Service{Q: q, Authz: authz.New(q)}
	can := func(name string, actor authz.Actor, a jigd.Approval, want bool) {
		t.Helper()
		got, err := rule.CanWithdraw(ctx, p, actor, a)
		if err != nil || got != want {
			t.Errorf("%s: puede %v (%v), se esperaba %v", name, got, err, want)
		}
	}
	can("la autora externa, sin permiso de escribir", authz.ActorOf(ana), held, true)
	can("otra persona externa", authz.ActorOf(eva), held, false)
	can("la autora externa con un token", authz.ActorOf(ana).WithToken(authz.TokenScope{}), held, false)
	can("quien la unió", authz.ActorOf(carmen), held, true)
	can("quien aplicó la sugerencia", authz.ActorOf(mara), held, true)
	can("un tercero que sí puede aprobar", authz.ActorOf(luis), held, false)
	can("quien la unió, con un token", authz.ActorOf(carmen).WithToken(authz.TokenScope{}), held, false)
	agent := authz.ActorOf(carmen)
	agent.Kind = "agent"
	can("un agente", agent, held, false)
	// Lo que otra persona ya decidió no se retira.
	for _, state := range []string{"rejected", "approved", "blocked", "landed"} {
		done := held
		done.State = state
		can("ya "+state, authz.ActorOf(carmen), done, false)
	}
	setRole(t, q, p, carmen, "reader")
	can("quien la unió y ya solo lee", authz.ActorOf(carmen), held, false)
	if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	p.Visibility = "private"
	can("la autora que ya no ve el proyecto", authz.ActorOf(ana), held, false)
}

func setRole(t *testing.T, q *store.Queries, p store.Project, u store.User, role string) {
	t.Helper()
	if err := q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &u.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
}
