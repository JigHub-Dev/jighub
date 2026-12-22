package tokens_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Un mantenedor de la organización administra sus agentes, pero un token de uno no le puede dar un proyecto privado que no ve.
func TestTokenDeAgenteDeOrganizacionNoDaMasDeLoQueSeTiene(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.other.ID, Role: "maintainer"}))
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "casa", DisplayName: "casa", ResponsibleOrgID: &e.org.ID})
	must(err)
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.priv.ID, UserID: &bot.ID, Role: "contributor"}))
	create := func(name string, projects ...uuid.UUID) (store.ApiToken, error) {
		_, tok, err := e.tok.Create(ctx, e.caller(e.other), tokens.CreateInput{Owner: bot, Name: name, Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: projects})
		return tok, err
	}
	rotate := func(id uuid.UUID) error {
		_, _, err := e.tok.Rotate(ctx, e.caller(e.other), id, 0)
		return err
	}

	_, err = create("todo")
	kind(t, err, accounts.KindForbidden, "sin lista, con un privado que no ve")
	_, err = create("abierto", e.pub.ID)
	must(err)

	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.priv.ID, UserID: &e.other.ID, Role: "contributor"}))
	all, err := create("todo")
	must(err)
	listed, err := create("cerrado", e.priv.ID)
	must(err)

	_, err = e.pool.Exec(ctx, "DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2", e.priv.ID, e.other.ID)
	must(err)
	kind(t, rotate(all.ID), accounts.KindForbidden, "rotar el de todo tras perder el acceso")
	kind(t, rotate(listed.ID), accounts.KindInvalid, "rotar el de lista tras perder el acceso")

	// Miembro de otra organización: sus internos también cuentan.
	_, err = e.pool.Exec(ctx, "DELETE FROM project_roles WHERE user_id = $1", bot.ID)
	must(err)
	_, err = create("solo-los-suyos")
	must(err)
	other, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	must(err)
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: bot.ID, Role: "contributor"}))
	_, err = create("fuera")
	kind(t, err, accounts.KindForbidden, "sin lista, con una organización donde no está")
}

// Con lista no basta poder leer el proyecto: quien solo es lector no saca un token con el que el agente escribe.
func TestTokenConListaDeAgenteDeOrganizacionExigeSuRol(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.other.ID, Role: "maintainer"}))
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "casa", DisplayName: "casa", ResponsibleOrgID: &e.org.ID})
	must(err)
	role := func(user uuid.UUID, r string) {
		t.Helper()
		must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.priv.ID, UserID: &user, Role: r}))
	}
	role(bot.ID, "contributor")
	role(e.other.ID, "reader")
	create := func() (store.ApiToken, error) {
		_, tok, err := e.tok.Create(ctx, e.caller(e.other), tokens.CreateInput{Owner: bot, Name: "cerrado", Permissions: []authz.Action{authz.ProjectLand}, ProjectIDs: []uuid.UUID{e.priv.ID}})
		return tok, err
	}

	_, err = create()
	kind(t, err, accounts.KindForbidden, "lector donde el agente es contribuidor")

	role(e.other.ID, "contributor")
	tok, err := create()
	must(err)
	role(e.other.ID, "reader")
	_, _, err = e.tok.Rotate(ctx, e.caller(e.other), tok.ID, 0)
	kind(t, err, accounts.KindForbidden, "rotar siendo ya solo lector")
}
