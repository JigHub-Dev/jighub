package api_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tokens"
)

func TestIssueViewsAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	full := f.token(t, f.ana, f.ana, authz.UserCommunity)
	const base = "/api/v1/user/issue-views"
	code, o, _ := f.send("POST", base, full, `{"name":"Lo mío","query":"asignado:yo is:open"}`)
	id, _ := o["id"].(string)
	if code != 201 || id == "" || o["query"] == "" {
		t.Fatalf("crear: %d %v", code, o)
	}
	if code, o, _ := f.send("GET", base, full, ""); code != 200 || len(o["views"].([]any)) != 1 {
		t.Fatalf("lista: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/"+id, full, `{"name":"Mías"}`); code != 200 || o["name"] != "Mías" {
		t.Fatalf("renombrar: %d %v", code, o)
	}
	// Un token limitado a un proyecto no ve las de la cuenta: su búsqueda puede nombrar otros.
	limited, _, err := f.tok.Create(context.Background(), f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "acotado",
		Permissions: []authz.Action{authz.UserCommunity}, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("GET", base, limited, ""); code != 403 {
		t.Fatalf("token limitado: %d", code)
	}
	// Las de otra cuenta no existen.
	other := f.token(t, f.beto, f.beto, authz.UserCommunity)
	if code, _, _ := f.send("DELETE", base+"/"+id, other, ""); code != 404 {
		t.Fatalf("borrar ajena: %d", code)
	}
	if code, _, _ := f.send("DELETE", base+"/"+id, full, ""); code != 204 {
		t.Fatalf("borrar: %d", code)
	}
}
