package api_test

import (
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

// Lo que se crea dentro de un tablero (ítem, campo, vista, informe) devuelve su id y el enlace web.
func TestCrearEnUnTableroDevuelveIDYEnlace(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	if err := f.q.UpsertOrgMember(t.Context(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgProjectCreate)
	base := "/api/v1/orgs/acme/boards"
	if code, o, _ := f.send("POST", base, tok, `{"title":"Plan"}`); code != 201 {
		t.Fatalf("tablero: %d %v", code, o)
	}

	for _, x := range []struct{ path, body, page string }{
		{"/1/items", `{"draft":{"title":"Borrador"}}`, "/acme/tableros/1"},
		{"/1/fields", `{"name":"Nota","kind":"text"}`, "/acme/tableros/1/ajustes"},
		{"/1/views", `{"name":"Mía","layout":"table"}`, "/acme/tableros/1?v="},
		{"/1/status-updates", `{"status":"on_track","body":"bien"}`, "/acme/tableros/1/informes"},
	} {
		code, o, _ := f.send("POST", base+x.path, tok, x.body)
		id, _ := o["id"].(string)
		if x.page == "/acme/tableros/1?v=" {
			x.page += id
		}
		if url, _ := o["url"].(string); code != 201 || id == "" || !strings.HasSuffix(url, x.page) {
			t.Fatalf("%s: %d %v", x.path, code, o)
		}
	}
}
