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

// GET …/schedule solo trae lo que quien pide puede leer: ni filas, ni hitos, ni totales de un proyecto ajeno.
func TestBoardScheduleAPI(t *testing.T) {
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
	cp := func(p store.Project) conv.Project {
		return conv.Project{ID: p.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: p.Slug}
	}
	add := func(p store.Project, title, mile, due string) {
		i, err := iss.Create(ctx, cp(p), actor, issues.CreateInput{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if mile != "" {
			m, err := iss.CreateMilestone(ctx, cp(p), actor, issues.MilestoneInput{Title: mile, Due: due})
			if err != nil {
				t.Fatal(err)
			}
			if err := iss.SetMilestone(ctx, cp(p), i.Number, actor, &m.ID); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := svc.AddIssue(ctx, b, p.ID, i.Number, actor); err != nil {
			t.Fatal(err)
		}
	}
	add(f.pub, "Uno", "v1", "2027-03-01")
	add(f.pub, "Dos", "", "")
	add(f.priv, "Reservado", "Lanzamiento reservado", "2031-07-09")
	if err := iss.AddBlocker(ctx, cp(f.pub), 1, actor, 2); err != nil {
		t.Fatal(err)
	}

	const path = "/api/v1/orgs/acme/boards/1/schedule"
	maint := f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectRead)
	reader := f.token(t, f.beto, f.beto, authz.OrgRead, authz.ProjectRead)
	if code, _, _ := f.send("GET", path, "", ""); code != 404 {
		t.Fatalf("un tablero interno sin token: %d", code)
	}
	code, obj, _ := f.send("GET", path, maint, "")
	if code != 200 || obj["total_items"].(float64) != 3 || obj["total_milestones"].(float64) != 2 || obj["truncated"].(bool) {
		t.Fatalf("ana: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", path, reader, "")
	if code != 200 || obj["total_items"].(float64) != 2 || obj["total_milestones"].(float64) != 1 {
		t.Fatalf("beto: %d %v", code, obj)
	}
	raw, _ := json.Marshal(obj)
	for _, no := range []string{"cerrado", "Reservado", "reservado", "2031-07-09", "hidden"} {
		if strings.Contains(string(raw), no) {
			t.Fatalf("asoma %q: %s", no, raw)
		}
	}
	first := obj["items"].([]any)[0].(map[string]any)
	waits := first["waits_for"].([]any)
	if first["from"] != "milestone" || first["ends_on"] != "2027-03-01" || len(waits) != 1 || waits[0].(map[string]any)["number"].(float64) != 2 {
		t.Fatalf("primero: %v", first)
	}
	if code, obj, _ := f.send("GET", path+"?limit=1", maint, ""); code != 200 || len(obj["items"].([]any)) != 1 || !obj["truncated"].(bool) {
		t.Fatalf("tope: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", path+"?date=Nada", maint, ""); code != 404 {
		t.Fatalf("campo inexistente: %d", code)
	}
}
