package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/tokens"
)

func (f *fixture) keyed(path, token, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w
}

// Repetir un POST con la misma Idempotency-Key no crea dos veces; otro token no recibe lo guardado.
func TestIdempotencyKey(t *testing.T) {
	f := setup(t)
	f.withIssues()
	const path = "/api/v1/projects/acme/abierto/issues"
	const body = `{"title":"una vez"}`
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	tok, other := f.token(t, f.ana, f.ana, perms...), f.token(t, f.ana, f.ana, perms...)

	first := f.keyed(path, tok, "k1", body)
	if first.Code != http.StatusCreated || first.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("primera: %d %s", first.Code, first.Body)
	}
	again := f.keyed(path, tok, "k1", body)
	if again.Code != http.StatusCreated || again.Body.String() != first.Body.String() || again.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("repetida: %d %s %v", again.Code, again.Body, again.Header())
	}
	if _, _, list := f.send("GET", path, tok, ""); len(list) != 1 {
		t.Fatalf("debía haber un issue: %v", list)
	}
	for name, w := range map[string]*httptest.ResponseRecorder{
		"otro cuerpo":   f.keyed(path, tok, "k1", `{"title":"otra"}`),
		"otra consulta": f.keyed(path+"?x=1", tok, "k1", body),
	} {
		if w.Code != 422 || !strings.Contains(w.Body.String(), "idempotency_key_reused") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := f.keyed(path, other, "k1", body); w.Code != http.StatusCreated || w.Header().Get("Idempotency-Replayed") != "" || w.Body.String() == first.Body.String() {
		t.Fatalf("otro token: %d %s", w.Code, w.Body)
	}
	// Lo que no salió bien no se recuerda.
	if w := f.keyed(path, tok, "k2", `{"title":""}`); w.Code < 400 {
		t.Fatalf("sin título: %d", w.Code)
	}
	if w := f.keyed(path, tok, "k2", body); w.Code != http.StatusCreated {
		t.Fatalf("corregido: %d %s", w.Code, w.Body)
	}
	if w := f.keyed(path, tok, strings.Repeat("k", 201), body); w.Code != 400 {
		t.Fatalf("clave larga: %d", w.Code)
	}
}

// Lo guardado no sale a un token revocado ni a quien perdió el acceso al proyecto.
func TestIdempotencyKeyPermisos(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ctx := context.Background()
	const path = "/api/v1/projects/acme/cerrado/issues"
	const body = `{"title":"privado"}`
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment}

	raw, row, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "revocable", Permissions: perms})
	if err != nil {
		t.Fatal(err)
	}
	if w := f.keyed(path, raw, "k", body); w.Code != http.StatusCreated {
		t.Fatalf("crear: %d %s", w.Code, w.Body)
	}
	if err := f.tok.Revoke(ctx, f.caller(f.ana), row.ID); err != nil {
		t.Fatal(err)
	}
	if w := f.keyed(path, raw, "k", body); w.Code != http.StatusUnauthorized {
		t.Fatalf("revocado: %d %s", w.Code, w.Body)
	}

	tok := f.token(t, f.ana, f.ana, perms...)
	if w := f.keyed(path, tok, "k", body); w.Code != http.StatusCreated {
		t.Fatalf("crear: %d %s", w.Code, w.Body)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2`, f.priv.ID, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	if w := f.keyed(path, tok, "k", body); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "privado") {
		t.Fatalf("sin acceso: %d %s", w.Code, w.Body)
	}
}

// Cada ruta que se salta la memoria existe: una renombrada no se queda fuera sin que se note.
func TestIdempotencySkippedRoutesExist(t *testing.T) {
	routes := allRoutes()
	for _, p := range api.IdempotencySkipped() {
		if !slices.Contains(routes, p) {
			t.Errorf("no existe la ruta %s", p)
		}
	}
}
