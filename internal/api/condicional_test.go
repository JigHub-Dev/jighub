package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Con If-Match solo escribe quien leyó lo que hay ahora.
func TestAPIIfMatch(t *testing.T) {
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
	const issues = "/api/v1/projects/acme/cerrado/issues"
	if rec := do("POST", issues, "", `{"title":"uno"}`); rec.Code != http.StatusCreated {
		t.Fatalf("crear: %d %s", rec.Code, rec.Body)
	}
	one := issues + "/1"
	read := do("GET", one, "", "")
	etag := read.Header().Get("ETag")
	if read.Code != http.StatusOK || etag == "" {
		t.Fatalf("leer: %d %q", read.Code, etag)
	}
	if rec := do("PATCH", one, etag, `{"title":"dos"}`); rec.Code != http.StatusOK {
		t.Fatalf("con el ETag de ahora: %d %s", rec.Code, rec.Body)
	}
	rec := do("PATCH", one, etag, `{"title":"tres"}`)
	if rec.Code != http.StatusPreconditionFailed || !strings.Contains(rec.Body.String(), "precondition_failed") {
		t.Fatalf("con el viejo: %d %s", rec.Code, rec.Body)
	}
	if got := do("GET", one, "", "").Body.String(); !strings.Contains(got, `"dos"`) {
		t.Errorf("se escribió con el ETag viejo: %s", got)
	}
	if rec := do("PATCH", one, "*", `{"title":"cuatro"}`); rec.Code != http.StatusOK {
		t.Errorf("con *: %d %s", rec.Code, rec.Body)
	}
	if rec := do("PATCH", one, "", `{"title":"cinco"}`); rec.Code != http.StatusOK {
		t.Errorf("sin If-Match: %d %s", rec.Code, rec.Body)
	}
	if rec := do("PATCH", issues+"/99", etag, `{"title":"x"}`); rec.Code != http.StatusPreconditionFailed {
		t.Errorf("lo que no existe: %d %s", rec.Code, rec.Body)
	}
}
