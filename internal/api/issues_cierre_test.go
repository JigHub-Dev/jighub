package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
)

func TestIssueCloseTiedToChange(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ctx := context.Background()
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	other := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment) // ni lo abrió ni hace triaje
	for _, title := range []string{"Uno", "Dos"} {
		if code, obj, _ := f.send("POST", base+"/issues", maint, `{"title":"`+title+`"}`); code != 201 {
			t.Fatalf("crear %s: %d %v", title, code, obj)
		}
	}
	link := func(issue, tx int, rel, closeWhen, notClosed string) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, `INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, close_when, not_closed)
			SELECT id, id, $1, $2, $3, $4, $5 FROM projects WHERE slug = 'abierto'`, issue, tx, rel, closeWhen, notClosed); err != nil {
			t.Fatal(err)
		}
	}
	link(1, 901, "refs", "entrar", "sin_permiso")
	link(2, 902, "fixes", "verde", "")

	for body, want := range map[string]int{
		`{"resolved_by":901}`: 400,
		`{"state":"closed","resolved_by":901,"without_tests":true}`:         400,
		`{"state":"closed","resolved_by":901,"state_reason":"not_planned"}`: 400,
		`{"state":"closed","resolved_by":999}`:                              422,
		`{"state":"closed","without_tests":true}`:                           409,
	} {
		if code, obj, _ := f.send("PATCH", base+"/issues/1", maint, body); code != want {
			t.Fatalf("%s: %d %v", body, code, obj)
		}
	}
	if code, _, _ := f.send("PATCH", base+"/issues/1", other, `{"state":"closed","resolved_by":901}`); code != 403 {
		t.Fatalf("sin triaje y ajeno: %d", code)
	}
	code, obj, _ := f.send("PATCH", base+"/issues/1", maint, `{"state":"closed","resolved_by":901}`)
	if code != 200 || obj["state"] != "closed" {
		t.Fatalf("resolved_by: %d %v", code, obj)
	}
	code, obj, _ = f.send("PATCH", base+"/issues/2", maint, `{"state":"closed","without_tests":true}`)
	if code != 200 || obj["state"] != "closed" {
		t.Fatalf("without_tests: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/issues/2", maint, `{"state":"closed","without_tests":true}`); code != 409 {
		t.Fatalf("ya cerrado: %d %v", code, obj)
	}
}
