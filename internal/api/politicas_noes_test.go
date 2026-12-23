package api_test

// Lo que una política de la organización deja fuera dice cuál es y qué hacer, igual para lo que existe y lo que no, y nada a
// quien no es de ella.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestElNoPorPoliticaDiceCualYQueHacer(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	fuera, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	ana, other := f.token(t, f.ana, f.ana, authz.ProjectRead), f.token(t, fuera, fuera, authz.ProjectRead)
	// ask llama desde una dirección que el servidor anota, como hace la puerta de la web.
	ask := func(path, token string) (int, string, map[string]any) {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "198.51.100.3:5555"
		req = req.WithContext(authz.WithOrigin(req.Context(), req.RemoteAddr))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		var obj map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &obj)
		msg, d := errDetails(obj)
		return w.Code, msg, d
	}
	check := func(policy, where string) {
		t.Helper()
		var seen []string
		for _, p := range []string{"/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/no-existe"} {
			code, msg, d := ask(p, ana)
			if code != http.StatusNotFound || d["policy"] != policy || d["organization"] != "acme" || !strings.Contains(msg, where) {
				t.Errorf("%s en %s: %d %q %v", policy, p, code, msg, d)
			}
			seen = append(seen, msg)
		}
		if seen[0] != seen[1] {
			t.Errorf("%s: distinguen lo que existe: %q y %q", policy, seen[0], seen[1])
		}
		if _, msg, d := ask("/api/v1/projects/acme/cerrado", other); d != nil || strings.Contains(msg, where) {
			t.Errorf("%s: se le cuenta a quien no es de la organización: %q %v", policy, msg, d)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	exec(`UPDATE organizations SET require_strong_auth = true WHERE id = $1`, f.org.ID)
	check("strong_auth", "https://hub.example.com/ajustes/seguridad")
	exec(`UPDATE organizations SET require_strong_auth = false WHERE id = $1`, f.org.ID)

	exec(`INSERT INTO org_networks (org_id, cidrs) VALUES ($1, '{192.0.2.0/24}')`, f.org.ID)
	check("network", "https://hub.example.com/orgs/acme/redes")
}

// Un token que no vale no dice por qué, pero sí que uno nuevo no basta si la cuenta está desactivada.
func TestElTokenQueNoValeDiceQueHacer(t *testing.T) {
	f := setup(t)
	code, obj, _, _ := f.get("/api/v1/user", "jh_no_vale")
	msg, _ := errDetails(obj)
	if code != http.StatusUnauthorized || !strings.Contains(msg, "/ajustes/tokens") || !strings.Contains(msg, "desactivada") {
		t.Errorf("%d %q", code, msg)
	}
}
