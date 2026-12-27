package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/codesearch"
	"jighub/internal/idioma"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/quota"
	"jighub/internal/textos"
)

// En una instalación sencilla (sin imágenes de issues, subida de fotos, correo, sitios ni expresiones regulares), cada
// función apagada dice qué está apagado y con qué se activa, en los dos idiomas, y MCP no anuncia lo que no puede hacer.
func TestLoApagadoSeExplica(t *testing.T) {
	codesearch.SetRegexOff(true)
	t.Cleanup(func() { codesearch.SetRegexOff(false) })
	(&migrate.Service{}).SetOff(true)
	t.Cleanup(func() { (&migrate.Service{}).SetOff(false) })

	e := newEnv(t)
	e.login(t)
	token := e.newToken(t, "todo", "project.read", "project.comment", "project.settings", "user.profile", "user.notifications", "org.profile")

	call := func(method, path, body, lang, auth string) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost:8080/api/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept-Language", lang)
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		var out struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out.Error.Message
	}

	img := `{"content_base64":"aGk="}`
	for _, c := range []struct {
		method, path, body string
		code               int
		setting            string
	}{
		{http.MethodPost, "/projects/equipo/jig/issue-images", img, 404, "JIGHUB_ISSUE_IMAGES"},
		{http.MethodPut, "/user/avatar", img, 403, "JIGHUB_FOTO_SUBIDA"},
		{http.MethodPut, "/orgs/equipo/image", img, 403, "JIGHUB_FOTO_SUBIDA"},
		{http.MethodPut, "/user/today/email", `{"frequency":"dia"}`, 409, "JIGHUB_SMTP_ADDR"},
		{http.MethodGet, "/search/code?q=a%2B&regex=true", "", 422, "JIGHUB_REGEX"},
		{http.MethodGet, "/projects/equipo/jig/site", "", 404, "JIGHUB_SITES_DOMAIN"},
	} {
		for lang, who := range map[string]string{"es": "quien la administra", "en": "whoever administers"} {
			code, msg := call(c.method, c.path, c.body, lang, token)
			if code != c.code || !strings.Contains(msg, c.setting) || !strings.Contains(msg, who) {
				t.Errorf("%s %s (%s): %d %q", c.method, c.path, lang, code, msg)
			}
		}
	}
	if code, _ := call(http.MethodPost, "/projects/equipo/jig/issue-images", img, "es", ""); code != http.StatusUnauthorized {
		t.Errorf("sin token: %d", code)
	}

	for es, setting := range map[string]string{
		migrate.Soon:                                "JIGHUB_MIGRATE",
		onboarding.PushMirrorSoon:                   "JIGHUB_GIT_PUSH_MIRROR",
		quota.ErrSingleCompany.Error():              "JIGHUB_MODE=single",
		textos.CodigoBuscaSampleRegex.En(idioma.ES): "JIGHUB_REGEX",
	} {
		en, ok := textos.MensajeAPI(idioma.EN, http.StatusConflict, es)
		if !ok || en == es || !strings.Contains(es, setting) || !strings.Contains(en, setting) {
			t.Errorf("%q en inglés: %q %v", es, en, ok)
		}
	}

	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	s, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	have := map[string]bool{}
	for tool, err := range s.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		have[tool.Name] = true
	}
	for _, name := range []string{"upload_issue_image", "set_profile_photo", "set_org_image", "set_instance_quota", "set_instance_org_plan", "set_site", "migrate_project"} {
		if have[name] {
			t.Errorf("anuncia %s, que aquí no puede funcionar", name)
		}
	}
	for _, name := range []string{"remove_profile_photo", "remove_org_image", "instance_quotas", "get_migration"} {
		if !have[name] {
			t.Errorf("falta %s, que sí funciona", name)
		}
	}
}
