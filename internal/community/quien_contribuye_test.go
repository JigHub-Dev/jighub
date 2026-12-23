package community_test

import (
	"slices"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

func handles(list []community.Contributor) []string {
	out := []string{}
	for _, c := range list {
		out = append(out, c.Handle)
	}
	return out
}

// Quién contribuye va por orden alfabético, con quién responde por cada agente; lo revertido, lo oculto y quien está bloqueado
// no hacen aparecer a nadie, y el volumen no cambia nada.
func TestQuienContribuye(t *testing.T) {
	e := newEnv(t)
	p := e.publico(t, "gente")
	mk := func(h string) store.User {
		u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	revertida, vieja, muda := mk("revertida"), mk("abel"), mk("muda")
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET agent_public = true WHERE id = $1`, e.bot.ID); err != nil {
		t.Fatal(err)
	}
	// El agente de ana hace veinte cambios y abel uno: el orden es el alfabético.
	for i := int64(1); i <= 20; i++ {
		e.land(t, p, i, "robot-ana", "ana", "t", time.Hour)
	}
	e.land(t, p, 21, "abel", "abel", "t", 200*24*time.Hour)
	e.land(t, p, 22, "abel", "abel", "t", time.Hour)
	e.land(t, p, 23, "revertida", "revertida", "t", time.Hour)
	e.revert(t, p, 24, 23)
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO land_reviews (project_id, tx, state, reviewer_kind, reviewer_id, reviewer_name) VALUES ($1, 1, 'ok', 'user', $2, 'beto')`,
		p.ID, e.beto.ID); err != nil {
		t.Fatal(err)
	}

	from, to := community.ContributorWindow(90, time.Now())
	got, err := e.svc.Contributors(e.ctx, authz.Anonymous(), p, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if h := handles(got.People); !slices.Equal(h, []string{vieja.Handle, "beto"}) {
		t.Fatalf("personas: %v (la de lo revertido, %s, no sale)", h, revertida.Handle)
	}
	if len(got.Agents) != 1 || got.Agents[0].Handle != "robot-ana" || got.Agents[0].Responsible != "ana" || got.Agents[0].ResponsibleKind != "user" {
		t.Fatalf("agentes: %+v", got.Agents)
	}
	if got.People[0].New || !got.People[1].New || !slices.Equal(got.People[1].Does, []string{community.DidReviews}) {
		t.Fatalf("quién es nuevo y qué hizo: %+v", got.People)
	}

	// Un responsable que oculta su perfil no se nombra, y un perfil oculto se cuenta sin nombre.
	for _, u := range []store.User{e.ana, e.beto, muda} {
		if err := e.q.SetUserProfileFlags(e.ctx, store.SetUserProfileFlagsParams{ID: u.ID, ProfileHidden: true}); err != nil {
			t.Fatal(err)
		}
	}
	got, err = e.svc.Contributors(e.ctx, authz.Anonymous(), p, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if got.Unnamed != 1 || len(got.Agents) != 1 || got.Agents[0].Responsible != "" || !got.Agents[0].ResponsibleHidden {
		t.Fatalf("ocultos: %+v", got)
	}

	// Con un bloqueo de por medio, ni se nombra ni se cuenta para quien mira.
	if err := e.svc.BlockUser(e.ctx, muda, vieja); err != nil {
		t.Fatal(err)
	}
	got, err = e.svc.Contributors(e.ctx, authz.ActorOf(muda), p, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if h := handles(got.People); slices.Contains(h, vieja.Handle) {
		t.Fatalf("con bloqueo: %v", h)
	}
	// Bloqueado en el proyecto: no sale para nadie.
	if err := e.svc.BlockInProject(e.ctx, e.ana, p.ID, e.beto, "spam"); err != nil {
		t.Fatal(err)
	}
	got, err = e.svc.Contributors(e.ctx, authz.Anonymous(), p, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if got.Unnamed != 0 {
		t.Fatalf("un bloqueado del proyecto tampoco se cuenta: %+v", got)
	}
}
