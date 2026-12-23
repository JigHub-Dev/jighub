package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Guardar una búsqueda y crear un equipo devuelven además la página web.
func TestBusquedaYEquipoDevuelvenSuPagina(t *testing.T) {
	f := setup(t)
	f.a.SetCommunity(api.CommunityTools{Pool: f.pool})
	// Crear equipos es de quien mantiene la organización.
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserCommunity, authz.OrgTeams)

	code, o, _ := f.send("POST", "/api/v1/user/saved-searches", ana, `{"query":"algo-que-buscar"}`)
	if web, _ := o["url"].(string); code != 201 || !strings.HasSuffix(web, "/ajustes/busquedas") {
		t.Fatalf("búsqueda: %d %v", code, o)
	}
	f.h = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	code, o, _ = f.send("POST", "/api/v1/orgs/acme/teams", ana, `{"slug":"revisores"}`)
	if o["url"] != "https://hub.example.com/orgs/acme/equipos/revisores" || code != 201 {
		t.Fatalf("equipo: %d %v", code, o)
	}
	beto := f.token(t, f.beto, f.beto, authz.OrgRead, authz.OrgTeams)
	if code, o, _ = f.send("POST", "/api/v1/orgs/acme/teams", beto, `{"slug":"otros"}`); code != 403 {
		t.Fatalf("equipo de quien no mantiene: %d %v", code, o)
	}
}
