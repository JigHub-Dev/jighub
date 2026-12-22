package tokens_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// El trabajo de CI baja por la dirección de `download_url` con el mismo token con el que publica.
func TestCIDescargarPaquete(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	jd := jigdtest.Start(t)
	jd.Create("cerrado", map[string]string{"README.md": "# cerrado\n"})
	srv, err := web.New(ctx, config.Config{Mode: config.ModeSingle, BaseURL: issuer, OrgSlug: c.org.Slug, OrgName: c.org.Name,
		DataDir: t.TempDir(), SecretKey: base64.StdEncoding.EncodeToString(c.master), JigdAudiences: []string{aud}}, c.pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	c.policy(t, func(in *accounts.CIPolicyInput) {
		in.Permissions = []authz.Action{authz.PackagePublish}
	})
	resp, oe := c.swap(c.tok(t, nil), func(r *tokens.ExchangeRequest) { r.Audience = c.ex.RegistryAudience() })
	if oe != nil {
		t.Fatalf("canje: %v", oe)
	}
	do := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, issuer+path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w
	}
	if w := do(http.MethodPut, "/registry/generic/acme/cerrado/instalador/1.0/app.bin", resp.AccessToken, "hola"); w.Code != http.StatusCreated {
		t.Fatalf("publicar: %d %.300s", w.Code, w.Body)
	}
	const download = "/acme/cerrado/paquetes/generic/instalador/descargar/1.0"
	if w := do(http.MethodGet, download, resp.AccessToken, ""); w.Code != http.StatusOK || w.Body.String() != "hola" {
		t.Errorf("descarga con el token de CI: %d %.300s", w.Code, w.Body)
	}
	if w := do(http.MethodGet, download, "a.b.c", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("un token inventado: %d", w.Code)
	}
	if w := do(http.MethodGet, "/acme/cerrado/versiones.atom", resp.AccessToken, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("el token del registro solo vale para paquetes: %d", w.Code)
	}
}
