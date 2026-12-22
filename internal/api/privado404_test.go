package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// La lista y el alta de tableros de una organización que no se ve responden como las de una que no existe.
func TestAPITablerosDeLoQueNoSeVe(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	if _, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "qx-oculta", Name: "Oculta", Private: true}); err != nil {
		t.Fatal(err)
	}
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := f.token(t, carla, carla, authz.ProjectRead, authz.OrgRead, authz.OrgProjectCreate)
	const hidden, missing = "/api/v1/orgs/qx-oculta/boards", "/api/v1/orgs/qx-nada/boards"
	for _, tc := range []struct{ method, token, body string }{
		{"GET", "", ""},
		{"GET", outsider, ""},
		{"POST", outsider, `{"title":"x"}`},
	} {
		hc, hobj, _ := f.send(tc.method, hidden, tc.token, tc.body)
		mc, mobj, _ := f.send(tc.method, missing, tc.token, tc.body)
		he, _ := hobj["error"].(map[string]any)
		me, _ := mobj["error"].(map[string]any)
		if hc != 404 || mc != 404 || he["code"] != me["code"] || he["message"] != me["message"] {
			t.Errorf("%s (token %t): %d %v; lo inexistente: %d %v", tc.method, tc.token != "", hc, he, mc, me)
		}
	}
	// Sin token, el alta pide uno antes de buscar nada: el mismo 401 exista o no la organización.
	hc, _, _ := f.send("POST", hidden, "", `{"title":"x"}`)
	mc, _, _ := f.send("POST", missing, "", `{"title":"x"}`)
	if hc != 401 || mc != 401 {
		t.Errorf("alta sin token: %d y %d", hc, mc)
	}
}
