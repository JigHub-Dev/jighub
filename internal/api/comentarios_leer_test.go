package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// El comentario suelto da el ETag con el que se edita sin pisar a otro: con el viejo, 412 y no se escribe.
func TestLeerUnComentarioYEditarSinPisar(t *testing.T) {
	f := setup(t)
	f.withIssues()
	mine := f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead, authz.ProjectComment)
	do := func(method, path, ifMatch, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "198.51.100.3:5555"
		req.Header.Set("Authorization", "Bearer "+mine)
		req.Header.Set("Content-Type", "application/json")
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req)
		return rec
	}
	const base = "/api/v1/projects/acme/cerrado/issues"
	for _, title := range []string{"uno", "dos"} {
		if rec := do("POST", base, "", `{"title":"`+title+`"}`); rec.Code != http.StatusCreated {
			t.Fatalf("crear: %d %s", rec.Code, rec.Body)
		}
	}
	code, o, _ := f.send("POST", base+"/1/comments", mine, `{"body":"primero"}`)
	if code != http.StatusCreated {
		t.Fatalf("comentar: %d %v", code, o)
	}
	id := o["id"].(string)
	one := base + "/1/comments/" + id
	read := do("GET", one, "", "")
	etag := read.Header().Get("ETag")
	if read.Code != http.StatusOK || etag == "" || !strings.Contains(read.Body.String(), `"primero"`) {
		t.Fatalf("leer: %d %q %s", read.Code, etag, read.Body)
	}
	if rec := do("GET", base+"/2/comments/"+id, "", ""); rec.Code != http.StatusNotFound {
		t.Errorf("en otro issue: %d %s", rec.Code, rec.Body)
	}
	if rec := do("PATCH", one, etag, `{"body":"segundo"}`); rec.Code != http.StatusOK {
		t.Fatalf("con el ETag de ahora: %d %s", rec.Code, rec.Body)
	}
	if rec := do("PATCH", one, etag, `{"body":"tercero"}`); rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("con el viejo: %d %s", rec.Code, rec.Body)
	}
	if got := do("GET", one, "", "").Body.String(); !strings.Contains(got, `"segundo"`) {
		t.Errorf("se escribió con el ETag viejo: %s", got)
	}
	if rec := do("PATCH", one, "", `{"body":"sin condición"}`); rec.Code != http.StatusOK {
		t.Errorf("sin If-Match: %d %s", rec.Code, rec.Body)
	}
}
