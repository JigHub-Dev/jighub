package tokens_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func TestCIPublicarPaquetes(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	registry := func(r *tokens.ExchangeRequest) { r.Audience = c.ex.RegistryAudience() }
	can := func(a authz.Actor, act authz.Action, p store.Project) bool {
		return c.az.Can(ctx, a, act, authz.ProjectRes(p))
	}

	// El token del registro es Bearer: donde se exige DPoP no se entrega.
	c.ex.RequireDPoP = true
	dpop := c.policy(t, func(in *accounts.CIPolicyInput) { in.Permissions = []authz.Action{authz.PackagePublish} })
	if _, oe := c.swap(c.tok(t, nil), registry); oe == nil {
		t.Fatal("dio un token Bearer exigiendo DPoP")
	}
	c.ex.RequireDPoP = false
	if err := c.acc.DeleteCITrust(ctx, c.caller(c.person), c.target(), dpop.ID); err != nil {
		t.Fatal(err)
	}

	// Sin package.publish en la política se puede instalar, pero no publicar, aunque pueda entrar cambios.
	sin := c.policy(t, nil)
	resp0, oe := c.swap(c.tok(t, nil), registry)
	if oe != nil {
		t.Fatalf("canje de solo lectura: %v", oe)
	}
	reader, err := c.ex.PackageActor(ctx, resp0.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if !can(reader, authz.PackageRead, c.priv) || can(reader, authz.PackagePublish, c.priv) {
		t.Error("una política que no da package.publish solo instala")
	}
	if err := c.acc.DeleteCITrust(ctx, c.caller(c.person), c.target(), sin.ID); err != nil {
		t.Fatal(err)
	}

	pol := c.policy(t, func(in *accounts.CIPolicyInput) {
		in.Permissions = []authz.Action{authz.ProjectRead, authz.PackagePublish}
	})
	resp, oe := c.swap(c.tok(t, nil), registry)
	if oe != nil {
		t.Fatalf("canje: %v", oe)
	}
	if resp.TokenType != "Bearer" {
		t.Errorf("tipo %q", resp.TokenType)
	}
	actor, err := c.ex.PackageActor(ctx, resp.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if !can(actor, authz.PackagePublish, c.priv) || !can(actor, authz.PackageRead, c.priv) {
		t.Error("debe publicar e instalar en el proyecto de la política")
	}
	if can(actor, authz.ProjectRead, c.priv) || can(actor, authz.ProjectLand, c.priv) || can(actor, authz.PackagePublish, c.pub) {
		t.Error("el token del registro solo vale para paquetes y solo en su proyecto")
	}
	// El de jigd no entra en el registro.
	jigd, oe := c.swap(c.tok(t, nil), nil)
	if oe != nil {
		t.Fatalf("canje para jigd: %v", oe)
	}
	if _, err := c.ex.PackageActor(ctx, jigd.AccessToken); err == nil {
		t.Error("el registro admitió un token hacia jigd")
	}
	// Pausar la política corta los tokens ya entregados.
	if err := c.acc.SetCITrustEnabled(ctx, c.caller(c.person), c.target(), pol.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ex.PackageActor(ctx, resp.AccessToken); err == nil {
		t.Error("la política pausada sigue valiendo")
	}
}

// El permiso de cada alcance vale solo en su proyecto: «leer A, publicar B» no publica en A.
func TestCIPaquetesAlcanceCruzado(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := c.pool.Exec(ctx, "UPDATE org_members SET role = 'owner' WHERE org_id = $1 AND user_id = $2", c.org.ID, c.person.ID)
	must(err)
	must(c.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: c.org.ID, UserID: c.agent.ID, Role: "reader"}))
	must(c.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: c.org.ID, ProjectID: c.pub.ID, UserID: &c.agent.ID, Role: "contributor"}))
	in := c.input()
	in.Permissions = []authz.Action{authz.ProjectRead, authz.PackagePublish}
	_, err = c.acc.CreateCITrust(ctx, c.caller(c.person), accounts.CITarget{Org: c.org}, in)
	must(err)
	resp, oe := c.swap(c.tok(t, nil), func(r *tokens.ExchangeRequest) {
		r.Audience, r.Project = c.ex.RegistryAudience(), ""
		r.Scope = "package:" + c.priv.ID.String() + ":read package:" + c.pub.ID.String() + ":publish"
	})
	if oe != nil {
		t.Fatalf("canje: %v", oe)
	}
	actor, err := c.ex.PackageActor(ctx, resp.AccessToken)
	must(err)
	can := func(act authz.Action, p store.Project) bool { return c.az.Can(ctx, actor, act, authz.ProjectRes(p)) }
	if !can(authz.PackageRead, c.priv) || !can(authz.PackagePublish, c.pub) || !can(authz.PackageRead, c.pub) {
		t.Error("cada alcance vale en su proyecto")
	}
	if can(authz.PackagePublish, c.priv) {
		t.Error("el permiso de publicar de un proyecto valió en otro")
	}
}
