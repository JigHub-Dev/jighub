package api_test

import (
	"context"
	"encoding/json"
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

// GET …/charts solo cuenta lo que quien pide puede leer.
func TestBoardChartsAPI(t *testing.T) {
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
	actor := conv.User(f.ana.ID, "ana")
	b, err := svc.Create(ctx, f.org.ID, actor, boards.BoardInput{Title: "Plan", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.Project{f.pub, f.priv} {
		i, err := iss.Create(ctx, conv.Project{ID: p.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: p.Slug}, actor, issues.CreateInput{Title: "Pieza de " + p.Slug})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.AddIssue(ctx, b, p.ID, i.Number, actor); err != nil {
			t.Fatal(err)
		}
	}

	const path = "/api/v1/orgs/acme/boards/1/charts"
	maint := f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectRead)
	reader := f.token(t, f.beto, f.beto, authz.OrgRead, authz.ProjectRead)
	if code, _, _ := f.send("GET", path, "", ""); code != 404 {
		t.Fatalf("un tablero interno sin token: %d", code)
	}
	code, obj, _ := f.send("GET", path+"?by=proyecto", maint, "")
	if code != 200 || obj["total_items"].(float64) != 2 || len(obj["rows"].([]any)) != 2 {
		t.Fatalf("ana: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", path+"?by=proyecto", reader, "")
	if code != 200 || obj["total_items"].(float64) != 1 || len(obj["rows"].([]any)) != 1 {
		t.Fatalf("beto: %d %v", code, obj)
	}
	raw, _ := json.Marshal(obj)
	for _, no := range []string{"cerrado\"", "hidden"} {
		if strings.Contains(string(raw), no) {
			t.Fatalf("asoma %q: %s", no, raw)
		}
	}
	// El campo «Estado» del tablero nuevo se puede nombrar; uno que no existe, no.
	if code, obj, _ := f.send("GET", path+"?by=Estado", maint, ""); code != 200 || obj["label"] != "Estado" {
		t.Fatalf("por nombre: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", path+"?by=Nada", maint, ""); code != 404 {
		t.Fatalf("dimensión inexistente: %d", code)
	}
	if code, _, _ := f.send("GET", path+"?q="+strings.Repeat("a", 501), maint, ""); code != 422 {
		t.Fatalf("filtro largo: %d", code)
	}
}
