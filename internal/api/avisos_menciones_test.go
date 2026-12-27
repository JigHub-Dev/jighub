package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestAPIAvisosConMenciones(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{MentionText: func(n store.ListNoticesForUserRow) (string, string) {
		return n.FromName + " te mencionó", "/" + n.OrgSlug + "/" + n.ProjectSlug
	}})
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	if err := f.pool.QueryRow(ctx, `INSERT INTO conv_notices (recipient_user_id, project_id, kind, subject_kind, subject_key, from_name, excerpt)
		VALUES ($1, $2, 'mention', 'land', '1', 'ana', 'extracto privado') RETURNING id`, f.beto.ID, f.priv.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO notifications (user_id, kind, urgency, subject, title, updated_at) VALUES ($1, 'sancion', 'inmediata', 's', 'Aviso viejo', now() - interval '1 day')`, f.beto.ID); err != nil {
		t.Fatal(err)
	}
	mine := f.token(t, f.beto, f.beto, authz.UserRead, authz.UserNotifications)
	other := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications)
	path := "/api/v1/user/notifications/" + id.String()

	code, _, arr := f.send("GET", "/api/v1/user/notifications", mine, "")
	if code != http.StatusOK || len(arr) != 2 || arr[0].(map[string]any)["id"] != id.String() || arr[0].(map[string]any)["state"] != "nueva" || arr[0].(map[string]any)["body"] != "extracto privado" {
		t.Fatalf("la mención va en la lista, lo más nuevo primero: %d %v", code, arr)
	}
	// Las palabras de MentionText están en español: a quien tiene la cuenta en inglés se le dice en inglés.
	if title := arr[0].(map[string]any)["title"]; title != "ana te mencionó" {
		t.Fatalf("en español: %v", title)
	}
	if err := f.q.SetUserLanguage(ctx, store.SetUserLanguageParams{ID: f.beto.ID, Language: "en"}); err != nil {
		t.Fatal(err)
	}
	if _, _, en := f.send("GET", "/api/v1/user/notifications", mine, ""); en[0].(map[string]any)["title"] != "ana mentioned you in land 1" {
		t.Fatalf("en inglés: %v", en[0])
	}
	code, obj, page := f.send("GET", "/api/v1/user/notifications?limit=1", mine, "")
	if code != http.StatusOK || len(page) != 1 || obj["next_cursor"] == nil {
		t.Fatalf("paginado: %d %v %v", code, obj, page)
	}
	if code, obj, _ := f.send("PUT", path, other, `{"state":"hecha"}`); code != http.StatusNotFound {
		t.Fatalf("la de otra cuenta no se marca: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", path, mine, `{"saved":true}`); code != http.StatusOK || obj["saved"] != true {
		t.Fatalf("guardar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", path, mine, `{"state":"vista"}`); code != http.StatusOK || obj["saved"] != true || obj["state"] != "nueva" {
		t.Fatalf("vista no quita lo guardado: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", path, mine, `{"state":"hecha"}`); code != http.StatusOK || obj["state"] != "hecha" {
		t.Fatalf("marcar leída: %d %v", code, obj)
	}
	if _, _, arr := f.send("GET", "/api/v1/user/notifications", mine, ""); len(arr) != 1 {
		t.Fatalf("la leída sale de la lista: %v", arr)
	}
	if _, _, arr := f.send("GET", "/api/v1/user/notifications?done=true", mine, ""); len(arr) != 2 {
		t.Fatalf("con done sale al final: %v", arr)
	}

	if _, err := f.pool.Exec(ctx, "DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2", f.priv.ID, f.beto.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, arr := f.send("GET", "/api/v1/user/notifications?done=true", mine, ""); len(arr) != 1 {
		t.Fatalf("lo de un proyecto que ya no lee no sale: %v", arr)
	}
	if code, obj, _ := f.send("PUT", path, mine, `{"state":"hecha"}`); code != http.StatusNotFound {
		t.Fatalf("ni se marca: %d %v", code, obj)
	}
}
