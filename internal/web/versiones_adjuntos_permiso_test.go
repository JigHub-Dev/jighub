package web_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Ataque: mientras llega el adjunto se pierde el permiso, se archiva el proyecto o se cierra la sesión. No se guarda nada.
func TestAdjuntoRevisaElPermisoDespuesDeRecibir(t *testing.T) {
	for _, c := range []struct {
		name, change string
		status       int
	}{
		{"rol rebajado", `UPDATE project_roles SET role = 'reader' WHERE user_id = (SELECT id FROM users WHERE handle = 'beto')`, http.StatusForbidden},
		{"sin acceso al proyecto", `DELETE FROM project_roles WHERE user_id = (SELECT id FROM users WHERE handle = 'beto')`, http.StatusNotFound},
		{"proyecto archivado", `UPDATE projects SET archived_at = now() WHERE slug = 'jig'`, http.StatusForbidden},
		{"sesión cerrada", `DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE handle = 'beto')`, http.StatusUnauthorized},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.login(t)
			if w := e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v1"}, "cambio": {"1"}, "accion": {"publicar"}}); w.Code != http.StatusSeeOther {
				t.Fatalf("publicar: %d", w.Code)
			}
			org, err := e.q.GetOrgBySlug(t.Context(), "equipo")
			if err != nil {
				t.Fatal(err)
			}
			u, err := e.q.CreateUser(t.Context(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.q.AddOrgMember(t.Context(), store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "contributor"}); err != nil {
				t.Fatal(err)
			}
			p, err := e.q.GetProject(t.Context(), store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
				t.Fatal(err)
			}
			e.sessionFor(t, u.ID)
			var b bytes.Buffer
			mw := multipart.NewWriter(&b)
			fw, _ := mw.CreateFormFile("archivo", "app.bin")
			_, _ = fw.Write([]byte("binario"))
			_ = mw.Close()
			body := &hookReader{r: bytes.NewReader(b.Bytes()), hook: func() {
				if tag, err := e.pl.Exec(context.Background(), c.change); err != nil || tag.RowsAffected() == 0 {
					t.Errorf("cambio a mitad: %v %v", tag, err)
				}
			}}
			r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+attachPath, body)
			r.ContentLength = int64(b.Len())
			r.Header.Set("Content-Type", mw.FormDataContentType())
			r.Header.Set("Origin", "http://localhost:8080")
			r.AddCookie(e.cookie)
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			if w.Code != c.status || !strings.Contains(w.Body.String(), "No se guardó el adjunto") {
				t.Errorf("%d, quería %d", w.Code, c.status)
			}
			var n int
			if err := e.pl.QueryRow(t.Context(), "SELECT count(*) FROM release_attachments").Scan(&n); err != nil || n != 0 {
				t.Errorf("quedaron %d adjuntos (%v)", n, err)
			}
		})
	}
}
