package approvals_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Un agente retira solo lo que él mismo dejó retenido: ni lo de su responsable, ni lo de otro agente, ni sin permiso. Y no lo aprueba.
func TestAgenteRetiraSoloLoSuyo(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-agente", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	role := func(id uuid.UUID, r string) {
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &id, Role: r}); err != nil {
			t.Fatal(err)
		}
	}
	person := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		role(u.ID, "maintainer")
		return u
	}
	ana, mara := person("ana"), person("mara")
	agent := func(h string, of store.User) store.User {
		u, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: h, DisplayName: h, ResponsibleUserID: &of.ID})
		if err != nil {
			t.Fatal(err)
		}
		role(u.ID, "contributor")
		return u
	}
	bot, hermano, ajeno := agent("bot", ana), agent("hermano", ana), agent("ajeno", mara)
	with := func(u store.User, perms ...authz.Action) authz.Actor {
		scope := authz.TokenScope{Permissions: map[authz.Action]bool{}}
		for _, a := range perms {
			scope.Permissions[a] = true
		}
		return authz.ActorOf(u).WithToken(scope)
	}
	propose := func(u store.User) authz.Actor { return with(u, authz.ProjectRead, authz.ProjectPropose) }

	for name, c := range map[string]struct {
		actor  authz.Actor
		fields map[string]any
		want   error
	}{
		"lo suyo":                {propose(bot), map[string]any{"agent": "bot"}, nil},
		"de su subagente":        {propose(bot), map[string]any{"agent": "bot/pruebas"}, nil},
		"sin permiso":            {with(bot, authz.ProjectRead), map[string]any{"agent": "bot"}, approvals.ErrNotYours},
		"sin token":              {authz.ActorOf(bot), map[string]any{"agent": "bot"}, approvals.ErrNotYours},
		"de su responsable":      {propose(bot), map[string]any{"agent": "ana"}, approvals.ErrNotYours},
		"escrito por otro":       {propose(bot), map[string]any{"agent": "bot", "author": "ana"}, approvals.ErrNotYours},
		"de otro agente suyo":    {propose(hermano), map[string]any{"agent": "bot"}, approvals.ErrNotYours},
		"de otro dueño":          {propose(ajeno), map[string]any{"agent": "bot"}, approvals.ErrNotYours},
		"con otro responsable":   {propose(bot), map[string]any{"agent": "bot", "responsible": map[string]any{"id": "user:" + mara.ID.String(), "kind": "user"}}, approvals.ErrNotYours},
		"una persona con token":  {propose(ana), map[string]any{"agent": "ana"}, approvals.ErrNotYours},
		"de propuesta que no es": {propose(bot), map[string]any{"agent": "bot", "motive": "Unir x (propuesta #9 de @ana)"}, approvals.ErrNotYours},
	} {
		fj := &jigUnaAprobacion{state: "pending", fields: c.fields}
		svc := approvals.Service{Q: q, Authz: authz.New(q), JD: fj.client(t)}
		if _, err := svc.Decide(ctx, c.actor, p, "A1", true, "", ""); !errors.Is(err, approvals.ErrForbidden) && c.actor.Kind == "agent" {
			t.Errorf("%s: un agente aprobó: %v", name, err)
		}
		res, err := svc.Withdraw(ctx, c.actor, p, "A1", "")
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v (quiero %v)", name, err, c.want)
			continue
		}
		if c.want != nil {
			if len(fj.decided) != 0 {
				t.Errorf("%s: llegó a jig %v", name, fj.decided)
			}
			continue
		}
		if res.State != "rejected" || len(fj.decided) != 1 {
			t.Errorf("%s: %+v %v", name, res, fj.decided)
		}
		if res, err := svc.Withdraw(ctx, c.actor, p, "A1", ""); err != nil || !res.Repeated {
			t.Errorf("%s, repetido: %+v %v", name, res, err)
		}
	}
}
