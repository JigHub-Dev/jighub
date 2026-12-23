package api_test

import (
	"context"
	"strconv"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Más de 50 informes de un tablero se siguen con `next_cursor`, sin repetir ni saltarse ninguno; con 50 o menos no aparece.
func TestInformesDeTableroSeSiguenConCursor(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	token := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgProjectCreate, authz.ProjectRead)
	if code, obj, _ := f.send("POST", "/api/v1/orgs/acme/boards", token, `{"title":"Plan"}`); code != 201 {
		t.Fatalf("tablero: %d %v", code, obj)
	}
	const url = "/api/v1/orgs/acme/boards/1/status-updates"
	board, err := svc.Get(context.Background(), f.org.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Directo a la base: 51 publicaciones seguidas chocarían con los topes de escritura, que aquí no se prueban.
	publish := func(i int) {
		t.Helper()
		if _, err := f.q.InsertBoardStatusUpdate(context.Background(), store.InsertBoardStatusUpdateParams{BoardID: board.ID,
			Status: "on_track", Body: strconv.Itoa(i), AuthorID: f.ana.ID}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 50 {
		publish(i)
	}
	code, obj, _, _ := f.get(url, token)
	if code != 200 || len(obj["data"].([]any)) != 50 || obj["next_cursor"] != nil || obj["truncated"] != nil {
		t.Fatalf("justo una página: %d %v", code, obj["next_cursor"])
	}
	publish(50)
	code, obj, _, _ = f.get(url, token)
	next, _ := obj["next_cursor"].(string)
	if code != 200 || len(obj["data"].([]any)) != 50 || obj["truncated"] != true || next == "" {
		t.Fatalf("primera página: %d truncated=%v cursor=%q", code, obj["truncated"], next)
	}
	code, obj, _, _ = f.get(url+"?cursor="+next, token)
	rows, _ := obj["data"].([]any)
	if code != 200 || len(rows) != 1 || rows[0].(map[string]any)["body"] != "0" || obj["next_cursor"] != nil {
		t.Fatalf("segunda página: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(url+"?cursor=%21", token); code != 400 || errCode(obj) != "invalid_cursor" {
		t.Errorf("cursor roto: %d %v", code, obj)
	}
}
