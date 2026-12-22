package web_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// hooked manda body y corre change en la base cuando el servidor empieza a leerlo, ya pasados los permisos.
func (e *env) hooked(t *testing.T, path, ctype string, body []byte, change string) *httptest.ResponseRecorder {
	t.Helper()
	src := &hookReader{r: bytes.NewReader(body), hook: func() {
		if tag, err := e.pl.Exec(context.Background(), change); err != nil || tag.RowsAffected() == 0 {
			t.Errorf("cambio a mitad: %v %v", tag, err)
		}
	}}
	r := httptest.NewRequest(http.MethodPost, origin+path, src)
	r.ContentLength = int64(len(body))
	r.Header.Set("Content-Type", ctype)
	r.Header.Set("Origin", origin)
	r.Header.Set("Accept", "application/json")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// Quien pierde la sesión mientras llega la lista no se entera de qué hay en el tronco.
func TestRevisarSubidaReleeLaSesion(t *testing.T) {
	e := newSubEnv(t)
	w := e.hooked(t, "/equipo/jig/subir/revisar", "application/json", []byte(`{"files":[{"p":"a.go","s":10}]}`), `DELETE FROM sessions`)
	if w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "a.go") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

// La portada no se cambia si, mientras llegaba, se cerró la sesión o se archivó el proyecto.
func TestPortadaReleeElPermiso(t *testing.T) {
	for _, c := range []struct {
		name, change string
		status       int
	}{
		{"sesión cerrada", `DELETE FROM sessions`, http.StatusUnauthorized},
		{"proyecto archivado", `UPDATE projects SET archived_at = now() WHERE slug = 'jig'`, http.StatusForbidden},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.login(t)
			expect(t, e.get(t, "/equipo/jig/ajustes/presentacion"), 200)
			var b bytes.Buffer
			mw := multipart.NewWriter(&b)
			fw, _ := mw.CreateFormFile("portada", "portada.jpg")
			_, _ = fw.Write(photo(t))
			_ = mw.Close()
			w := e.hooked(t, "/equipo/jig/ajustes/portada", mw.FormDataContentType(), b.Bytes(), c.change)
			if w.Code != c.status {
				t.Errorf("%d, quería %d", w.Code, c.status)
			}
			var n int
			if err := e.pl.QueryRow(t.Context(), "SELECT count(*) FROM project_covers").Scan(&n); err != nil || n != 0 {
				t.Errorf("quedaron %d portadas (%v)", n, err)
			}
		})
	}
}
