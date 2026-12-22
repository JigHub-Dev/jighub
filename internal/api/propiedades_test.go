package api_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestPropiedadesPorAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	az := authz.New(f.q)
	f.a = api.New(api.Deps{Q: f.q, Authz: az, Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	f.h = f.a
	mk := func(h, role string) store.User {
		u, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: role}); err != nil {
				t.Fatal(err)
			}
		}
		return u
	}
	olga, outsider := mk("olga", "owner"), mk("fuera", "")
	team, err := f.acc.CreateProperty(ctx, f.caller(olga), f.org, accounts.PropertyInput{Name: "equipo", Kind: accounts.PropertyText})
	if err != nil {
		t.Fatal(err)
	}

	perms := []authz.Action{authz.ProjectRead, authz.ProjectSettings, authz.OrgRead}
	ana := f.token(t, f.ana, f.ana, perms...)
	beto := f.token(t, f.beto, f.beto, perms...)
	out := f.token(t, outsider, outsider, perms...)
	narrow := f.token(t, f.ana, f.ana, authz.ProjectRead)

	const list = "/api/v1/orgs/acme/projects"
	const defs = "/api/v1/orgs/acme/properties"
	const priv = "/api/v1/projects/acme/cerrado/properties"
	const pub = "/api/v1/projects/acme/abierto/properties"

	if code, obj, arr := f.send("GET", defs, ana, ""); code != 200 || len(arr) != 1 || arr[0].(map[string]any)["name"] != "equipo" {
		t.Fatalf("definiciones: %d %v", code, obj)
	}
	code, obj, _ := f.send("PATCH", priv, ana, `{"properties":{"Equipo":"pagos"}}`)
	if code != 200 || obj["properties"].(map[string]any)["equipo"] != "pagos" {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", priv, ana, `{"properties":{"nada":"x"}}`); code != 400 {
		t.Fatalf("propiedad desconocida: %d %v", code, obj)
	}
	// Ana no administra el proyecto público; un token sin project.settings tampoco cambia el privado.
	for name, c := range map[string]struct{ route, tok string }{"sin rol": {pub, ana}, "sin permiso": {priv, narrow}} {
		if code, obj, _ := f.send("PATCH", c.route, c.tok, `{"properties":{"equipo":"mio"}}`); code != 403 {
			t.Fatalf("%s: %d %v", name, code, obj)
		}
	}

	// Filtrar no enseña lo que no se puede leer: el privado tiene «pagos» y Beto no lo ve.
	if code, obj, arr := f.send("GET", list+"?property=equipo:pagos", ana, ""); code != 200 || len(arr) != 1 || arr[0].(map[string]any)["slug"] != "cerrado" {
		t.Fatalf("filtro de Ana: %d %v", code, obj)
	}
	if code, obj, arr := f.send("GET", list+"?property=equipo:pagos", beto, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("filtro de Beto: %d %v", code, obj)
	}
	if err := f.acc.SetProjectProperties(ctx, f.caller(olga), f.pub, map[uuid.UUID]string{team.ID: "web"}); err != nil {
		t.Fatal(err)
	}
	if code, obj, arr := f.send("GET", list+"?property=equipo:WEB", beto, ""); code != 200 || len(arr) != 1 || arr[0].(map[string]any)["slug"] != "abierto" {
		t.Fatalf("filtro del público: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", list+"?property=equipo", ana, ""); code != 400 {
		t.Fatalf("filtro mal escrito: %d %v", code, obj)
	}

	// Quien no es de la organización no las ve, ni en lo público, y sin filtro sigue viendo los públicos.
	for _, tok := range []string{out, ""} {
		if code, obj, _ := f.send("GET", list+"?property=equipo:web", tok, ""); code != 404 {
			t.Fatalf("filtro desde fuera: %d %v", code, obj)
		}
		if code, obj, _ := f.send("GET", list+"?property=nada:x", tok, ""); code != 404 {
			t.Fatalf("desde fuera no se dice qué propiedades hay: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("GET", pub, out, ""); code != 404 {
		t.Fatalf("valores de un público desde fuera: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", defs, out, ""); code != 404 {
		t.Fatalf("definiciones desde fuera: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", pub, "", ""); code != 401 {
		t.Fatalf("anónimo: %d", code)
	}
	if code, obj, arr := f.send("GET", list, out, ""); code != 200 || len(arr) != 1 {
		t.Fatalf("lista sin filtro: %d %v", code, obj)
	}

	// Sin valor: cada quien cuenta solo entre los que puede leer. A «cerrado», que Beto no ve, le falta la nueva.
	if _, err := f.acc.CreateProperty(ctx, f.caller(olga), f.org, accounts.PropertyInput{Name: "zona", Kind: accounts.PropertyText, Required: true}); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("PATCH", pub, f.token(t, olga, olga, perms...), `{"properties":{"zona":"sur"}}`); code != 200 {
		t.Fatalf("poner zona: %d %v", code, obj)
	}
	if code, obj, arr := f.send("GET", list+"?property=zona:", ana, ""); code != 200 || len(arr) != 1 || arr[0].(map[string]any)["slug"] != "cerrado" {
		t.Fatalf("sin valor de Ana: %d %v", code, obj)
	}
	if code, obj, arr := f.send("GET", list+"?property=zona:", beto, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("sin valor de Beto: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", list+"?property=zona:", out, ""); code != 404 {
		t.Fatalf("sin valor desde fuera: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", priv, ana, "")
	if missing, _ := obj["missing"].([]any); code != 200 || len(missing) != 1 || missing[0] != "zona" {
		t.Fatalf("lo que falta: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", priv, ana, `{"properties":{"zona":""}}`); code != 400 {
		t.Fatalf("vaciar una obligatoria: %d %v", code, obj)
	}
}
