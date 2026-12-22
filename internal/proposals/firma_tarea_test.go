package proposals

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/secret"
	"jighub/internal/store"
)

// Ataque: una tarea de jighub por un agente de organización usa solo el token con el que llegó la propuesta, vivo y emitido por
// quien todavía la administra; ningún otro del agente.
func TestTareaDeFondoDeAgenteDeOrganizacion(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	must(err)
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "web", Name: "Web", JigdProject: "web", Visibility: "private"})
	must(err)
	boss, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "jefa", DisplayName: "jefa"})
	must(err)
	must(q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: boss.ID, Role: "maintainer"}))
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "casa", DisplayName: "casa", ResponsibleOrgID: &org.ID})
	must(err)
	must(q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &bot.ID, Role: "contributor"}))
	s := &Service{q: q}

	token := func(raw string, ttl time.Duration) uuid.UUID {
		row, err := q.CreateToken(ctx, store.CreateTokenParams{UserID: bot.ID, Name: raw, Prefix: "jh_agt_x", TokenHash: secret.Hash(raw),
			Permissions: []string{"project.read", "project.land"}, CreatedBy: &boss.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(ttl), Valid: true}})
		must(err)
		return row.ID
	}
	var proposal uuid.UUID
	must(pool.QueryRow(ctx, `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name)
		VALUES ($1, 1, 'x', 1, 'agent', $2, 'casa') RETURNING id`, p.ID, bot.ID).Scan(&proposal))
	signer := func() authz.Actor {
		a, _ := authz.ActorFrom(s.actAs(ctx, p, bot, proposal))
		return a
	}
	origin, other := token("origen", time.Hour), token("otro", time.Hour)
	if a := signer(); a.Token != nil {
		t.Errorf("sin origen apuntado no vale ningún token: %+v", a.Token)
	}
	must(q.SetProposalOrigin(ctx, store.SetProposalOriginParams{ID: proposal, AuthorID: bot.ID, TokenID: &origin}))
	if a := signer(); a.Token == nil || a.Token.ID != origin {
		t.Errorf("debe actuar con el token de origen: %+v", a.Token)
	}
	if _, err := pool.Exec(ctx, "UPDATE api_tokens SET expires_at = now() - interval '1 second' WHERE id = $1", origin); err != nil {
		t.Fatal(err)
	}
	if a := signer(); a.Token != nil {
		t.Errorf("caducado el de origen no vale otro (%s): %+v", other, a.Token)
	}
	if _, err := pool.Exec(ctx, "UPDATE api_tokens SET expires_at = now() + interval '1 hour' WHERE id = $1", origin); err != nil {
		t.Fatal(err)
	}
	must(q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: boss.ID, Role: "reader"}))
	if a := signer(); a.Token != nil {
		t.Errorf("quien emitió el token ya no administra: %+v", a.Token)
	}
}
