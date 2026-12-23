package api_test

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

func TestAPITraerDiscusiones(t *testing.T) {
	f := setup(t)
	f.withIssues()
	access := func(_ context.Context, u store.User, _ store.Project) (bool, bool) {
		return u.ID == f.ana.ID, u.ID == f.ana.ID
	}
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q), Access: access, Pool: f.pool})
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, text := range map[string]string{
		"discusiones/1/discusion.json":    `{"numero":1,"titulo":"Traída de fuera","categoria":"general","autor":"ana","creada":"2025-01-02T10:00:00Z"}`,
		"discusiones/1/comentarios.jsonl": `{"id":"a","papel":"comment","autor":"beto","texto":"Hola","creado":"2025-01-02T11:00:00Z"}`,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(text))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	post := func(tok, kind string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/projects/acme/abierto/discussions/import", bytes.NewReader(buf.Bytes()))
		req.RemoteAddr = "198.51.100.3:5555"
		req.Header.Set("Content-Type", kind)
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		return w
	}
	comment := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if w := post(comment, "application/zip"); w.Code != http.StatusForbidden {
		t.Errorf("sin mantener: %d %s", w.Code, w.Body.String())
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if w := post(maint, "text/plain"); w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("otro tipo: %d %s", w.Code, w.Body.String())
	}
	w := post(maint, "application/zip")
	if w.Code != http.StatusOK || object(w)["created"] != float64(1) || object(w)["comments"] != float64(1) {
		t.Fatalf("traer: %d %s", w.Code, w.Body.String())
	}
}
