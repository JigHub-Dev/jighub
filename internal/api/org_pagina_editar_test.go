package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// La página de la organización la cambia su dueño con org.profile; ni otra organización, ni un miembro, ni un token sin la marca.
func TestAPICambiarPaginaDeOrganizacion(t *testing.T) {
	f := setup(t)
	// Cambiar la página pasa por cuentas: sin ellas la API contesta 503.
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	f.h = f.a
	f.withTools(t)
	f.withCommunity()
	ctx := context.Background()
	role := func(u store.User, r string) {
		t.Helper()
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: r}); err != nil {
			t.Fatal(err)
		}
	}
	role(f.ana, "owner")
	role(f.bot, "contributor")
	other, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	const path, body = "/api/v1/orgs/acme/profile", `{"name":"Acme Norte","description":"Hacemos jig.","links":[{"label":"Guía","url":"https://example.org/g"}]}`

	if code, _, _ := f.send("PATCH", path, "", body); code != 401 {
		t.Errorf("anónimo: %d", code)
	}
	if code, _, _ := f.send("PATCH", path, f.token(t, f.ana, f.ana, authz.OrgRead), body); code != 403 {
		t.Errorf("dueña sin la marca: %d", code)
	}
	if code, _, _ := f.send("PATCH", path, f.token(t, f.beto, f.beto, authz.OrgProfile), body); code != 403 {
		t.Errorf("miembro que no es dueño: %d", code)
	}
	owner := f.token(t, f.ana, f.ana, authz.OrgProfile)
	if code, _, _ := f.send("PATCH", "/api/v1/orgs/otra/profile", owner, body); code != 404 {
		t.Errorf("otra organización: %d", code)
	}
	code, obj, _ := f.send("PATCH", path, owner, body)
	if code != 200 || obj["name"] != "Acme Norte" || obj["description"] != "Hacemos jig." {
		t.Fatalf("dueña con la marca: %d %v", code, obj)
	}
	// Solo cambia lo que viene, y un fallo de validación no deja nada a medias.
	if code, _, _ := f.send("PATCH", path, owner, `{"name":"Otro nombre","website":"ftp://x"}`); code == 200 {
		t.Error("un sitio que no es https no se acepta")
	}
	got, err := f.q.GetOrg(ctx, f.org.ID)
	if err != nil || got.Name != "Acme Norte" || got.Description != "Hacemos jig." || got.Slug != "acme" {
		t.Fatalf("guardado: %+v %v", got, err)
	}
	if o, err := f.q.GetOrg(ctx, other.ID); err != nil || o.Name != "Otra" || o.Description != "" {
		t.Errorf("la otra organización cambió: %+v %v", o, err)
	}

	// Fijados: solo proyectos públicos de la organización, sin repetir; sin la marca tampoco.
	for _, bad := range []string{`{"pins":["acme/cerrado"]}`, `{"pins":["acme/no-existe"]}`, `{"pins":["acme/abierto","acme/abierto"]}`} {
		if code, obj, _ := f.send("PATCH", path, owner, bad); code != 422 {
			t.Errorf("%s: %d %v", bad, code, obj)
		}
	}
	if code, _, _ := f.send("PATCH", path, f.token(t, f.bot, f.ana, authz.OrgRead), `{"pins":["acme/abierto"]}`); code != 403 {
		t.Errorf("un agente sin la marca no fija: %d", code)
	}
	if code, obj, _ := f.send("PATCH", path, owner, `{"pins":["acme/abierto"]}`); code != 200 {
		t.Fatalf("fijar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", path, "", ""); code != 200 || len(obj["pins"].([]any)) != 1 {
		t.Errorf("la página trae lo fijado: %d %v", code, obj)
	}
	bot := f.token(t, f.bot, f.ana, authz.OrgProfile)
	if code, obj, _ := f.send("PATCH", path, bot, `{"description":"Desde un agente."}`); code != 200 {
		t.Fatalf("agente de la dueña: %d %v", code, obj)
	}
	role(f.ana, "maintainer")
	if code, _, _ := f.send("PATCH", path, bot, `{"description":"Ya no."}`); code != 403 {
		t.Errorf("con el responsable sin ser dueño: %d", code)
	}
}

// Si falla la escritura del resto de la página, el nombre tampoco cambia.
func TestAPIPaginaDeOrganizacionEntraEntera(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	f.h = f.a
	f.withCommunity()
	ctx := context.Background()
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `CREATE FUNCTION falla_prueba() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''falla''; END';
		CREATE TRIGGER falla_prueba BEFORE INSERT ON org_links FOR EACH ROW EXECUTE FUNCTION falla_prueba()`); err != nil {
		t.Fatal(err)
	}
	code, _, _ := f.send("PATCH", "/api/v1/orgs/acme/profile", f.token(t, f.ana, f.ana, authz.OrgProfile),
		`{"name":"Acme Norte","links":[{"label":"Guía","url":"https://example.org/g"}]}`)
	if code != 500 {
		t.Fatalf("la escritura que falla: %d", code)
	}
	if got, err := f.q.GetOrg(ctx, f.org.ID); err != nil || got.Name != "Acme" {
		t.Errorf("el nombre cambió a medias: %q %v", got.Name, err)
	}
}
