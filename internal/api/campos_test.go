package api_test

import (
	"fmt"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Los tableros igual: el campo y lo que admite.
func TestElNoDeUnTableroDiceElCampo(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	if err := f.q.UpsertOrgMember(t.Context(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgProjectCreate)
	for _, c := range []struct{ cuerpo, campo string }{
		{`{"title":""}`, "title"},
		{`{"title":"x","visibility":"secreta"}`, "visibility"},
	} {
		code, obj, _ := f.send("POST", "/api/v1/orgs/acme/boards", maint, c.cuerpo)
		if msg, d := errDetails(obj); code != 422 || d["field"] != c.campo {
			t.Errorf("%s: %d %q %v, quería %s", c.cuerpo, code, msg, d, c.campo)
		}
	}
}

// El «no» a un dato dice en error.details qué campo es y qué admite.
func TestElNoAUnDatoDiceElCampo(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.a.SetTools(api.Tools{Labels: labels.New(f.q, conv.New(f.pool, f.q))})
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectSettings)

	if code, obj, _ := f.send("POST", base+"/milestones", maint, `{"title":"v1"}`); code != 201 {
		t.Fatalf("hito: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/issues", maint, `{"title":"uno"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	}
	for _, c := range []struct{ metodo, ruta, cuerpo, campo, clave, quiere string }{
		{"POST", "/issues", `{"title":""}`, "title", "max", "200"},
		{"POST", "/issues", `{"title":"x","milestone":"v9"}`, "milestone", "allowed", "[v1]"},
		{"PATCH", "/issues/1", `{"state":"abierto"}`, "state", "allowed", "[open closed]"},
		{"POST", "/labels", `{"name":"x","color":"zz"}`, "color", "field", "color"},
	} {
		code, obj, _ := f.send(c.metodo, base+c.ruta, maint, c.cuerpo)
		msg, d := errDetails(obj)
		if code != 422 || d["field"] != c.campo || fmt.Sprint(d[c.clave]) != c.quiere {
			t.Errorf("%s %s %s: %d %q %v, quería %s con %s=%s", c.metodo, c.ruta, c.cuerpo, code, msg, d, c.campo, c.clave, c.quiere)
		}
	}
}
