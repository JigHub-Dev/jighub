package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Cada token y cada agente tienen su cupo, y todos juntos no pasan del techo de la cuenta: otro token no lo sube.
func TestRitmoDelResponsable(t *testing.T) {
	f := setup(t)
	lim := api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://x", TokenPerMinute: 2, AccountPerMinute: 3})
	ana := f.token(t, f.ana, f.ana, authz.UserRead)
	bot := f.token(t, f.bot, f.ana, authz.UserRead)
	otro := f.token(t, f.ana, f.ana, authz.UserRead)
	f.h = lim
	for i, c := range []struct {
		tok  string
		want int
	}{{ana, 200}, {ana, 200}, {ana, 429}, {bot, 200}, {bot, 429}, {otro, 429}} {
		if code, _, _, _ := f.get("/api/v1/user", c.tok); code != c.want {
			t.Fatalf("petición %d: %d, se esperaba %d", i, code, c.want)
		}
	}
}

// Los tokens no válidos tienen el cupo de un anónimo.
func TestCupoDeTokensMalos(t *testing.T) {
	lim := api.New(api.Deps{AnonPerMinute: 2})
	for i, want := range []bool{true, true, false} {
		if _, ok := lim.BadToken("192.0.2.1"); ok != want {
			t.Fatalf("intento %d: %v", i, ok)
		}
	}
}

// Los agentes de una organización gastan todos del cubo de la organización.
func TestRitmoDeLaOrganizacion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	org, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "enjambre", Name: "Enjambre"})
	if err != nil {
		t.Fatal(err)
	}
	member := func(u store.User, role authz.Role) {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: string(role)}); err != nil {
			t.Fatal(err)
		}
	}
	member(f.ana, authz.RoleOwner)
	var toks []string
	for _, h := range []string{"uno", "dos"} {
		agent, err := f.q.CreateAgent(ctx, store.CreateAgentParams{Handle: h, DisplayName: h, ResponsibleOrgID: &org.ID, CreatedBy: &f.ana.ID})
		if err != nil {
			t.Fatal(err)
		}
		member(agent, authz.RoleContributor)
		toks = append(toks, f.token(t, agent, f.ana, authz.UserRead))
	}
	f.h = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://x", TokenPerMinute: 1})
	for i, want := range []int{200, 429} {
		if code, _, _, _ := f.get("/api/v1/user", toks[i]); code != want {
			t.Fatalf("agente %d: %d, se esperaba %d", i, code, want)
		}
	}
}

// De su cupo común, un agente de organización se lleva como mucho la mitad: al otro le queda la suya.
func TestRitmoRepartidoEntreAgentes(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	org, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "reparto", Name: "Reparto"})
	if err != nil {
		t.Fatal(err)
	}
	member := func(u store.User, role authz.Role) {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: string(role)}); err != nil {
			t.Fatal(err)
		}
	}
	member(f.ana, authz.RoleOwner)
	var toks []string
	for _, h := range []string{"voraz", "otro", "tercero"} {
		agent, err := f.q.CreateAgent(ctx, store.CreateAgentParams{Handle: h, DisplayName: h, ResponsibleOrgID: &org.ID, CreatedBy: &f.ana.ID})
		if err != nil {
			t.Fatal(err)
		}
		member(agent, authz.RoleContributor)
		toks = append(toks, f.token(t, agent, f.ana, authz.UserRead))
	}
	lim := api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://x"})
	lim.SetOrgAgentsLimit(4)
	f.h = lim
	for i, c := range []struct{ agent, want int }{{0, 200}, {0, 200}, {0, 429}, {0, 429}, {1, 200}, {1, 200}, {2, 429}} {
		code, _, _, h := f.get("/api/v1/user", toks[c.agent])
		if code != c.want {
			t.Fatalf("petición %d: %d, se esperaba %d", i, code, c.want)
		}
		if code == 429 && h.Get("Retry-After") == "" {
			t.Fatalf("petición %d: falta Retry-After", i)
		}
	}
}
