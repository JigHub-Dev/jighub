package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// El lote cambia lo que encuentra aunque una referencia no sea de ningún ítem, y el tope se mira sobre las referencias pedidas.
func TestBoardBulkRefs(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	svc := boards.New(f.pool, f.q, iss, l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	cp := conv.Project{ID: f.pub.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: f.pub.Slug}
	if _, err := iss.Create(ctx, cp, conv.User(f.ana.ID, "ana"), issues.CreateInput{Title: "El login falla"}); err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgProjectCreate, authz.ProjectRead)
	base := "/api/v1/orgs/acme/boards"
	if code, obj, _ := f.send("POST", base, maint, `{"title":"Camino"}`); code != 201 {
		t.Fatalf("tablero: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/1/items", maint, `{"issue":"abierto#1"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", base+"/1/items/bulk", maint, `{"items":["abierto#999","abierto#1"],"action":"field","field":"Estado","value":"En curso"}`)
	if code != 200 || obj["changed"].(float64) != 1 || len(obj["failed"].([]any)) != 0 {
		t.Fatalf("con una que no está: %d %v", code, obj)
	}
	many := strings.TrimSuffix(strings.Repeat(`"abierto#1",`, boards.MaxBulk+1), ",")
	if code, obj, _ := f.send("POST", base+"/1/items/bulk", maint, `{"items":[`+many+`],"action":"field","field":"Estado","value":""}`); code != 422 {
		t.Fatalf("de más: %d %v", code, obj)
	}
}
