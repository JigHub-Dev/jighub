package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Dos editan la descripción del mismo tablero: con `text_version`, el segundo no pisa al primero.
func TestDescripcionDeTableroNoSePisa(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	if err := f.q.UpsertOrgMember(t.Context(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(t.Context(), f.org.ID, conv.User(f.ana.ID, "ana"), boards.BoardInput{Title: "Plan", Description: "a", Visibility: "internal"}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/orgs/acme/boards/1"
	tok := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgProjectCreate)

	code, o, _ := f.send("GET", path, tok, "")
	seen, _ := o["text_version"].(string)
	if code != 200 || seen == "" {
		t.Fatalf("el tablero trae su marca: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", path, tok, `{"description":"b","text_version":"`+seen+`"}`); code != 200 || o["text_version"] == seen {
		t.Fatalf("con la marca de ahora: %d %v", code, o)
	}
	// Con la marca vieja no cambia nada, tampoco lo que va en la misma petición.
	if code, o, _ := f.send("PATCH", path, tok, `{"description":"pisada","closed":true,"text_version":"`+seen+`"}`); code != 409 || errCode(o) != "text_changed" {
		t.Fatalf("marca vieja: %d %v", code, o)
	}
	if _, o, _ := f.send("GET", path, tok, ""); o["description"] != "b" || o["closed"] != false {
		t.Fatalf("no cambió nada: %v", o)
	}
}
