package api_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Lo que el token no puede ver responde igual que lo que no existe: mismo código, mismo código de error y mismo mensaje
// (solo cambia request_id). Cubre el token limitado a un proyecto y el sondeo de organizaciones, cuentas y proyectos privados.
func TestAPILoQueNoSeVeRespondeComoLoInexistente(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	ctx := context.Background()
	otra, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "qx-oculta", Name: "Oculta", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: otra.ID, Slug: "qx-secreto", Name: "Secreto", JigdProject: "qx-secreto", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "qx-bot", DisplayName: "Bot", ResponsibleOrgID: &otra.ID, CreatedBy: &f.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: otra.ID, UserID: f.ana.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.UserRead, authz.UserCommunity, authz.OrgRead}
	limited := func(owner store.User) string {
		t.Helper()
		raw, _, err := f.tok.Create(ctx, f.caller(owner), tokens.CreateInput{Owner: owner, Name: "limitado", Permissions: perms, ProjectIDs: []uuid.UUID{f.pub.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	// {método, lo que no se ve, lo que no existe, cuerpo}
	org := [][4]string{
		{"GET", "/api/v1/orgs/qx-oculta/profile", "/api/v1/orgs/qx-nada/profile", ""},
		{"PUT", "/api/v1/orgs/qx-oculta/follow", "/api/v1/orgs/qx-nada/follow", ""},
		{"DELETE", "/api/v1/orgs/qx-oculta/follow", "/api/v1/orgs/qx-nada/follow", ""},
	}
	account := [][4]string{
		{"GET", "/api/v1/users/qx-bot", "/api/v1/users/qx-nadie", ""},
		{"PUT", "/api/v1/users/qx-bot/follow", "/api/v1/users/qx-nadie/follow", ""},
		{"DELETE", "/api/v1/users/qx-bot/follow", "/api/v1/users/qx-nadie/follow", ""},
	}
	sec, none := "/api/v1/projects/qx-oculta/qx-secreto", "/api/v1/projects/qx-oculta/qx-ficticio"
	project := [][4]string{
		{"PUT", sec + "/star", none + "/star", ""},
		{"DELETE", sec + "/star", none + "/star", ""},
		{"GET", sec + "/watch", none + "/watch", ""},
		{"PUT", sec + "/watch", none + "/watch", `{"level":"todo"}`},
		{"DELETE", sec + "/watch", none + "/watch", ""},
	}
	same := func(token string, cases ...[][4]string) {
		t.Helper()
		for _, group := range cases {
			for _, c := range group {
				hc, hobj, _ := f.send(c[0], c[1], token, c[3])
				mc, mobj, _ := f.send(c[0], c[2], token, c[3])
				he, _ := hobj["error"].(map[string]any)
				me, _ := mobj["error"].(map[string]any)
				if hc != 404 || mc != 404 || he["code"] != me["code"] || he["message"] != me["message"] {
					t.Errorf("%s %s: %d %v; lo inexistente: %d %v", c[0], c[1], hc, he, mc, me)
				}
			}
		}
	}

	// Token limitado a un proyecto: nada de la otra organización de su titular, ni el perfil no público de su agente.
	ana := limited(f.ana)
	same(ana, org, account, project)
	if code, _, _, _ := f.get("/api/v1/users/claude-ana", ana); code != 200 {
		t.Errorf("su propio agente sí: %d", code)
	}
	if code, _, _, _ := f.get("/api/v1/users/qx-bot", f.token(t, f.ana, f.ana, authz.UserRead, authz.OrgRead)); code != 200 {
		t.Errorf("sin límite de proyectos, quien es de la organización ve a su agente: %d", code)
	}

	// Quien no es de la organización no puede confirmarla por ninguna ruta.
	free := f.token(t, carla, carla, perms...)
	same(free, org, account, project)

	// Lo que puso mientras veía lo puede retirar; la respuesta no cuenta nada, y un token limitado no llega.
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: otra.ID, UserID: carla.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][3]string{
		{"PUT", "/api/v1/orgs/qx-oculta/follow", ""},
		{"PUT", "/api/v1/users/qx-bot/follow", ""},
		{"PUT", sec + "/star", ""},
		{"PUT", sec + "/watch", `{"level":"todo"}`},
	} {
		if code, obj, _ := f.send(c[0], c[1], free, c[2]); code != 200 {
			t.Fatalf("%s %s siendo de la organización: %d %v", c[0], c[1], code, obj)
		}
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, otra.ID, carla.ID); err != nil {
		t.Fatal(err)
	}
	retire := []string{"/api/v1/orgs/qx-oculta/follow", "/api/v1/users/qx-bot/follow", sec + "/star", sec + "/watch"}
	narrow := limited(carla)
	same(narrow, org[2:], account[2:], project[1:2], project[4:])
	for _, path := range retire {
		code, obj, _ := f.send("DELETE", path, free, "")
		if code != 200 {
			t.Fatalf("retirar lo propio %s: %d %v", path, code, obj)
		}
		for _, k := range []string{"followers", "stars"} {
			if n, has := obj[k]; has && n != float64(0) {
				t.Errorf("%s no debe contar %s de lo que ya no se ve: %v", path, k, n)
			}
		}
	}
	// Retirado, vuelve a ser como lo inexistente.
	same(free, org[2:], account[2:], project[1:2], project[4:])
}
