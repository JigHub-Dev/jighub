package tokens_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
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

// agenteEnDos deja a beto de mantenedor en la organización del agente y de dueño en otra donde el agente tiene un proyecto.
func agenteEnDos(t *testing.T) (e *env, bot store.User, other store.Organization, theirs store.Project) {
	t.Helper()
	e = newEnv(t)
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
	other, err = e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	must(err)
	theirs, err = e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "ajeno", Name: "Ajeno", JigdProject: "ajeno", Visibility: "private"})
	must(err)
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: e.other.ID, Role: "owner"}))
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: other.ID, ProjectID: theirs.ID, UserID: &bot.ID, Role: "contributor"}))
	return e, bot, other, theirs
}

// En la nube la petición ve una sola organización: quien tiene fuera de ella los roles del agente puede emitir su token.
func TestTokenDeAgenteDeOrganizacionConRolesFueraEnLaNube(t *testing.T) {
	e, bot, _, theirs := agenteEnDos(t)
	app := dbtest.CloudPool(t, e.pool)
	svc := tokens.New(app, authz.New(store.New(app)))
	ctx := rls.WithOrg(context.Background(), e.org.ID)
	for name, projects := range map[string][]uuid.UUID{"todo": nil, "cerrado": {theirs.ID}} {
		_, tok, err := svc.Create(ctx, e.caller(e.other), tokens.CreateInput{Owner: bot, Name: name, Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: projects})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, _, err := svc.Rotate(ctx, e.caller(e.other), tok.ID, 0); err != nil {
			t.Fatalf("rotar %s: %v", name, err)
		}
	}
}

// El 2FA y el SSO de cada organización alcanzada los tiene que pasar quien emite; con lista, solo las de la lista.
func TestTokenDeAgenteDeOrganizacionExigeLoDeCadaOrganizacion(t *testing.T) {
	e, bot, other, theirs := agenteEnDos(t)
	ctx := context.Background()
	set := func(column string, on bool) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, "UPDATE organizations SET "+column+" = $2 WHERE id = $1", other.ID, on); err != nil {
			t.Fatal(err)
		}
	}
	create := func(ctx context.Context, name string, projects ...uuid.UUID) (store.ApiToken, error) {
		_, tok, err := e.tok.Create(ctx, e.caller(e.other), tokens.CreateInput{Owner: bot, Name: name, Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: projects})
		return tok, err
	}
	all, err := create(ctx, "todo")
	if err != nil {
		t.Fatal(err)
	}

	set("require_strong_auth", true)
	_, err = create(ctx, "sin-2fa")
	kind(t, err, accounts.KindForbidden, "sin lista, sin el 2FA que exige la otra")
	_, err = create(ctx, "sin-2fa-lista", theirs.ID)
	if err == nil {
		t.Fatal("con un proyecto de la que exige 2FA")
	}
	_, _, err = e.tok.Rotate(ctx, e.caller(e.other), all.ID, 0)
	kind(t, err, accounts.KindForbidden, "rotar sin el 2FA que exige la otra")
	if _, err := create(ctx, "solo-casa", e.pub.ID); err != nil {
		t.Fatalf("con lista no llega a la otra: %v", err)
	}
	set("require_strong_auth", false)

	set("require_sso", true)
	web := authz.WithSession(ctx, []byte("sesión sin SSO"))
	_, err = create(web, "sin-sso")
	kind(t, err, accounts.KindForbidden, "sesión sin el SSO que exige la otra")
	if _, err := create(web, "solo-casa-sso", e.pub.ID); err != nil {
		t.Fatalf("con lista no llega a la otra: %v", err)
	}
}

// El candado de acceso cubre también las otras organizaciones del agente: mientras una está ocupada dando o quitando, espera.
func TestTokenDeAgenteDeOrganizacionCierraSusOtrasOrganizaciones(t *testing.T) {
	e, bot, other, _ := agenteEnDos(t)
	ctx := context.Background()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE", other.ID); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	in := tokens.CreateInput{Owner: bot, Name: "todo", Permissions: []authz.Action{authz.ProjectRead}}
	if _, _, err := e.tok.Create(short, e.caller(e.other), in); err == nil {
		t.Fatal("se emitió sin esperar al candado de la otra organización")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.tok.Create(ctx, e.caller(e.other), in); err != nil {
		t.Fatal(err)
	}
}
