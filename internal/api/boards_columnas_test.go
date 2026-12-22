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

func TestBoardLimitsAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	if _, err := svc.Create(ctx, f.org.ID, conv.User(f.ana.ID, "ana"), boards.BoardInput{Title: "Camino"}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgProjectCreate)
	reader := f.token(t, f.beto, f.beto, authz.OrgRead)
	url := "/api/v1/orgs/acme/boards/1/fields/Estado/limits"

	if code, _, _ := f.send("PUT", url, reader, `{"limits":{"En curso":3}}`); code != 403 {
		t.Fatalf("sin permiso para editar el tablero: %d", code)
	}
	if code, _, _ := f.send("PUT", url, maint, `{"limits":{"En curso":3}}`); code != 204 {
		t.Fatalf("poner: %d", code)
	}
	code, obj, _ := f.send("GET", "/api/v1/orgs/acme/boards/1/fields", maint, "")
	if code != 200 {
		t.Fatalf("campos: %d", code)
	}
	limit := func(obj map[string]any) any {
		opts := obj["data"].([]any)[0].(map[string]any)["options"].([]any)
		return opts[1].(map[string]any)["limit"]
	}
	if limit(obj) != float64(3) {
		t.Fatalf("leer: %v", obj)
	}
	for body, want := range map[string]int{`{"limits":{"No está":3}}`: 422, `{"limits":{"En curso":1000}}`: 422} {
		if code, _, _ := f.send("PUT", url, maint, body); code != want {
			t.Fatalf("%s: %d", body, code)
		}
	}
	if code, _, _ := f.send("PUT", url, maint, `{"limits":{"En curso":null}}`); code != 204 {
		t.Fatalf("quitar: %d", code)
	}
	if _, obj, _ = f.send("GET", "/api/v1/orgs/acme/boards/1/fields", maint, ""); limit(obj) != nil {
		t.Fatalf("quitado: %v", obj)
	}
}
