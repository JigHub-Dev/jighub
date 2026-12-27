package api_test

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

// El estado del envío a git lo lee por la API quien tiene project.settings, como en la web, y nadie más; sin credenciales.
func TestQuienLeeElEstadoDelEnvio(t *testing.T) {
	e := setupEmpty(t)
	ctx := context.Background()
	const path, sealed, head = "/api/v1/projects/acme/cerrado/push-mirror", "s3llado-que-no-sale", "0123456789abcdef0123456789abcdef01234567"
	if _, err := e.pool.Exec(ctx, `INSERT INTO project_push_mirrors (org_id, project_id, url, branch, token_sealed, error, failures, next_run_at, last_tx, last_head, last_sent_at, tags_skipped)
		VALUES ($1, $2, 'https://git.example.com/copia.git', 'main', $3, 'fallo en https://usuario:clave@git.example.com/copia.git', 3, now() + interval '8 minutes', 7, $4, now(),
		'[{"tag":"v1.2","why":"ya_existe","here":"aaaaaaaaaaaaaaaa","there":"bbbbbbbbbbbbbbbb"},{"tag":"v2.0","why":"otro_tronco"}]')`,
		e.org.ID, e.priv.ID, []byte(sealed), head); err != nil {
		t.Fatal(err)
	}
	read := func(path, token, lang string) (int, string) {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "198.51.100.3:5555"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if lang != "" {
			req.Header.Set("Accept-Language", lang)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	state := func(body string) (m map[string]any) {
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		return m
	}
	settings := []authz.Action{authz.ProjectRead, authz.ProjectSettings}
	mantiene := e.token(t, e.ana, e.ana, settings...)

	code, body := read(path, mantiene, "")
	if code != http.StatusOK {
		t.Fatalf("quien mantiene: %d %s", code, body)
	}
	for _, secret := range []string{sealed, "clave@", "usuario:", "token"} {
		if strings.Contains(body, secret) {
			t.Errorf("la respuesta lleva %q: %s", secret, body)
		}
	}
	m := state(body)
	if m["status"] != "active" || m["last_change"] != float64(7) || m["last_sent_at"] == nil || m["next_retry_at"] == nil || m["last_commit"] != nil {
		t.Errorf("estado: %s", body)
	}
	for _, want := range []string{`"tag":"v1.2"`, "en otra confirmación (bbbbbbbbbb; aquí es aaaaaaaaaa)", `"why":"otro_tronco"`, "se cortó en otro tronco"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q: %s", want, body)
		}
	}
	if _, en := read(path, mantiene, "en"); !strings.Contains(en, "another trunk") {
		t.Errorf("en inglés: %s", en)
	}

	// Parado porque el destino divergió: dice a qué confirmación devolver la rama y no anuncia reintento.
	if _, err := e.pool.Exec(ctx, `UPDATE project_push_mirrors SET status = 'pausado', pause_reason = 'destino_divergio'`); err != nil {
		t.Fatal(err)
	}
	_, body = read(path, mantiene, "")
	if m = state(body); m["status"] != "paused" || m["last_commit"] != head || m["next_retry_at"] != nil {
		t.Errorf("parado: %s", body)
	}

	// Un agente solo llega con project.settings en su token y un rol que lo dé en el proyecto.
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.priv.ID, UserID: &e.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who, path, token string
		want             int
	}{
		{"sin token", path, "", http.StatusUnauthorized},
		{"token sin project.settings", path, e.token(t, e.ana, e.ana, authz.ProjectRead, authz.ProjectLand), http.StatusForbidden},
		{"agente que solo contribuye", path, e.token(t, e.bot, e.ana, settings...), http.StatusForbidden},
		{"miembro sin acceso al privado", path, e.token(t, e.beto, e.beto, settings...), http.StatusNotFound},
		{"contribuidor en el público", "/api/v1/projects/acme/abierto/push-mirror", e.token(t, e.beto, e.beto, settings...), http.StatusForbidden},
	} {
		code, body := read(c.path, c.token, "")
		if code != c.want {
			t.Errorf("%s: %d, se esperaba %d: %s", c.who, code, c.want, body)
		}
		if strings.Contains(body, "copia.git") || strings.Contains(body, "v1.2") {
			t.Errorf("%s ve datos del envío: %s", c.who, body)
		}
	}
}
