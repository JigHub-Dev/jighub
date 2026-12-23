package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Las rutas que definen propiedades y las ponen en varios proyectos: el permiso del token, todo o nada y borrar una en uso.
func TestDefinirPropiedadesPorAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	f.h = f.a
	mk := func(h, role string) store.User {
		u, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	olga, mante := mk("olga", "owner"), mk("mante", "maintainer")

	read := []authz.Action{authz.ProjectRead, authz.OrgRead}
	marked := append([]authz.Action{authz.OrgProperties}, read...)
	owner := f.token(t, olga, olga, marked...)
	unmarked := f.token(t, olga, olga, read...)
	notOwner := f.token(t, mante, mante, marked...)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.OrgRead)

	const defs = "/api/v1/orgs/acme/properties"
	const many = "/api/v1/orgs/acme/property-values"
	const priv = "/api/v1/projects/acme/cerrado/properties"
	const list = `{"name":"criticidad","type":"list","options":["alta","baja"]}`
	want := func(what, method, path, tok, body string, status int) map[string]any {
		t.Helper()
		code, obj, _ := f.send(method, path, tok, body)
		if code != status {
			t.Fatalf("%s: %d %v", what, code, obj)
		}
		return obj
	}
	values := func() map[string]any {
		t.Helper()
		v, _ := want("leer", "GET", priv, ana, "", 200)["properties"].(map[string]any)
		return v
	}

	want("definir sin marcar", "POST", defs, unmarked, list, 403)
	want("definir sin ser dueño", "POST", defs, notOwner, list, 403)
	want("definir", "POST", defs, owner, list, 201)
	want("nombre repetido", "POST", defs, owner, list, 409)
	want("cambiar sin marcar", "PUT", defs+"/criticidad", unmarked, list, 403)
	want("cambiar la que no existe", "PUT", defs+"/nada", owner, list, 404)
	want("cambiar", "PUT", defs+"/criticidad", owner, `{"name":"riesgo","type":"list","options":["alta","baja"]}`, 204)

	out := want("proyecto que no está en la organización", "PATCH", many, ana, `{"projects":["cerrado","ajeno"],"properties":{"riesgo":"alta"}}`, 400)
	e, _ := out["error"].(map[string]any)
	if msg, _ := e["message"].(string); !strings.Contains(msg, "«ajeno»") {
		t.Fatalf("se dice cuál: %v", out)
	}
	want("valor que no existe", "PATCH", many, ana, `{"projects":["cerrado"],"properties":{"riesgo":"media"}}`, 400)
	want("uno que no se puede cambiar", "PATCH", many, ana, `{"projects":["cerrado","abierto"],"properties":{"riesgo":"alta"}}`, 403)
	want("propiedad que no existe", "PATCH", many, ana, `{"projects":["cerrado"],"properties":{"nada":"x"}}`, 400)
	if v := values(); len(v) != 0 {
		t.Fatalf("lo rechazado no cambia ninguno: %v", v)
	}
	want("poner", "PATCH", many, ana, `{"projects":["cerrado"],"properties":{"riesgo":"alta"}}`, 200)
	if v := values(); v["riesgo"] != "alta" {
		t.Fatalf("puesta: %v", v)
	}

	want("borrar sin marcar", "DELETE", defs+"/riesgo", unmarked, "", 403)
	want("borrar una en uso", "DELETE", defs+"/riesgo", owner, "", 204)
	if v := values(); len(v) != 0 {
		t.Fatalf("sus valores se van con ella: %v", v)
	}
}
