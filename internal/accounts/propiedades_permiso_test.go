package accounts_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// conToken es u actuando con un token que lleva esos permisos.
func (e *env) conToken(u store.User, perms ...authz.Action) accounts.Caller {
	c := e.caller(u)
	ts := authz.TokenScope{Permissions: map[authz.Action]bool{}}
	for _, p := range perms {
		ts.Permissions[p] = true
	}
	c.Actor = c.Actor.WithToken(ts)
	return c
}

// Definir con un token pide org.properties marcado; a un agente no le basta marcarlo si quien responde por él no es dueño.
func TestElPermisoDePropiedadesDeUnToken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	define := func(c accounts.Caller, name string) error {
		_, err := e.svc.CreateProperty(ctx, c, e.org, accounts.PropertyInput{Name: name, Kind: accounts.PropertyText})
		return err
	}
	wantKind(t, define(e.conToken(e.owner, authz.OrgSettings, authz.ProjectSettings), "uno"), accounts.KindForbidden, "sin marcar")
	if err := define(e.conToken(e.owner, authz.OrgProperties), "uno"); err != nil {
		t.Fatalf("la dueña con el permiso marcado: %v", err)
	}
	for handle, c := range map[string]struct {
		de    store.User
		may   bool
		marks []authz.Action
	}{
		"bot-de-duena":      {e.owner, true, []authz.Action{authz.OrgProperties}},
		"bot-sin-marcar":    {e.owner, false, []authz.Action{authz.ProjectSettings}},
		"bot-de-mantenedor": {e.maint, false, []authz.Action{authz.OrgProperties}},
	} {
		bot := e.agenteDe(t, handle, c.de)
		if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: bot.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		err := define(e.conToken(bot, c.marks...), handle)
		if c.may && err != nil {
			t.Fatalf("%s: %v", handle, err)
		}
		if !c.may {
			wantKind(t, err, accounts.KindForbidden, handle)
		}
	}
}

// Poner en varios es todo o nada: un proyecto de otra organización o un valor que no existe no cambian ninguno. Borrar una
// propiedad en uso se lleva sus valores.
func TestPropiedadesEnVariosProyectos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.caller(e.owner)
	prop, err := e.svc.CreateProperty(ctx, owner, e.org, accounts.PropertyInput{Name: "criticidad", Kind: accounts.PropertyList, Options: []string{"alta", "baja"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "api", "API", "", "api", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	other := e.otraOrg(t)
	if _, err := e.svc.CreateProject(ctx, e.caller(e.admin), other, "ajeno", "Ajeno", "", "ajeno", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	values := func() map[uuid.UUID]map[uuid.UUID]string {
		t.Helper()
		all, err := accounts.ProjectPropertyValues(ctx, e.q, e.org.ID, []uuid.UUID{e.proj.ID, second.ID})
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	set := func(value string, slugs ...string) error {
		return e.svc.SetPropertiesOnProjects(ctx, owner, e.org, slugs, accounts.PropertyValues{prop.ID: value})
	}
	unchanged := func(what string) {
		t.Helper()
		if all := values(); all[e.proj.ID][prop.ID] != "" || all[second.ID][prop.ID] != "" {
			t.Fatalf("%s: no se cambia ninguno: %v", what, all)
		}
	}
	err = set("alta", "web", "ajeno", "api")
	wantKind(t, err, accounts.KindInvalid, "proyecto de otra organización")
	if !strings.Contains(err.Error(), "«ajeno»") {
		t.Fatalf("se dice cuál: %v", err)
	}
	unchanged("proyecto de otra organización")
	wantKind(t, set("media", "web", "api"), accounts.KindInvalid, "valor que no existe")
	unchanged("valor que no existe")

	if err := set("alta", "web", "api"); err != nil {
		t.Fatal(err)
	}
	if all := values(); all[e.proj.ID][prop.ID] != "alta" || all[second.ID][prop.ID] != "alta" {
		t.Fatalf("puesta en los dos: %v", all)
	}
	if err := e.svc.DeleteProperty(ctx, owner, e.org, prop.ID); err != nil {
		t.Fatalf("borrar una propiedad en uso: %v", err)
	}
	if all := values(); len(all[e.proj.ID]) != 0 || len(all[second.ID]) != 0 {
		t.Fatalf("sus valores se van con ella: %v", all)
	}
}
