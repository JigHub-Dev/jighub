package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

func TestPushMirrorEstadoYReintento(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"configured":true,"url":"https://git.ejemplo.com/x.git","branch":"main","status":"paused","reason":"credencial","last_error":"401"}`, &seen)
	got, err := s.pushMirror(ctx, pushMirrorInput{Project: "a/b"})
	if err != nil || seen != "GET /api/v1/projects/a/b/push-mirror" || !strings.Contains(got, "parado: credencial") || !strings.Contains(got, "Último error: 401") {
		t.Fatalf("%v %q\n%s", err, seen, got)
	}
	if _, err := s.pushMirror(ctx, pushMirrorInput{Project: "a/b", Retry: true}); err != nil || seen != "POST /api/v1/projects/a/b/push-mirror/retry" {
		t.Errorf("%v %q", err, seen)
	}
	ctx, s = codeSession(http.StatusOK, `{"configured":true,"url":"https://git.ejemplo.com/x.git","branch":"main","status":"active","next_retry_at":"2026-12-27T12:00:00Z","skipped_tags":[{"tag":"v2.0","message":"otro tronco"}],"skipped_tags_more":3}`, &seen)
	got, err = s.pushMirror(ctx, pushMirrorInput{Project: "a/b"})
	for _, want := range []string{"Todavía no se ha enviado nada.", "Próximo intento automático: 2026-12-27 12:00.", "- v2.0: otro tronco", "Y 3 más."} {
		if err != nil || !strings.Contains(got, want) {
			t.Errorf("falta %q: %v\n%s", want, err, got)
		}
	}
}

func TestListAppsDirectorioYDeOrganizacion(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"data":[{"client_id":"abc","name":"Robot","scopes":["read"],"installed":true,"all_projects":true}]}`, &seen)
	got, err := s.listApps(ctx, listAppsInput{Org: "a"})
	if err != nil || seen != "GET /api/v1/orgs/a/apps" || !strings.Contains(got, "Robot · activa · todos los proyectos") {
		t.Fatalf("%v %q\n%s", err, seen, got)
	}
	if _, err := s.listApps(ctx, listAppsInput{Usage: true}); err == nil {
		t.Error("usage sin app debe fallar")
	}

	// El directorio y la ficha dan los permisos como objetos; lo instalado, como textos.
	card := `{"client_id":"abc","name":"Robot","category":"ci","summary":"Compila","scopes":[{"scope":"read","label":"Leer","reason":"ver el código"}]}`
	ctx, s = codeSession(http.StatusOK, `{"data":[`+card+`]}`, &seen)
	got, err = s.listApps(ctx, listAppsInput{Query: "ro"})
	if err != nil || seen != "GET /api/v1/apps?q=ro" || !strings.Contains(got, "Robot · ci · Compila") {
		t.Errorf("%v %q\n%s", err, seen, got)
	}
	ctx, s = codeSession(http.StatusOK, card, &seen)
	got, err = s.listApps(ctx, listAppsInput{App: "abc"})
	if err != nil || seen != "GET /api/v1/apps/abc" || !strings.Contains(got, "read · Leer · ver el código") {
		t.Errorf("%v %q\n%s", err, seen, got)
	}
}

func TestCreateWebhookPreviewNoCrea(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"event":"land.created","body":"{}","bytes":2}`, &seen)
	got, err := s.createWebhook(ctx, createWebhookInput{Project: "a/b", BodyTemplate: "{}", Preview: true})
	if err != nil || seen != `POST /api/v1/projects/a/b/webhooks/template-preview {"body_template":"{}"}` || !strings.Contains(got, "no se creó") {
		t.Errorf("%v %q\n%s", err, seen, got)
	}
}

func TestUpdateWebhookDeUnaOrganizacion(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"id":"w","url":"https://x/…","active":false}`, &seen)
	off := false
	if _, err := s.updateWebhook(ctx, updateWebhookInput{Project: "a", Webhook: "w", Active: &off}); err != nil || seen != `PATCH /api/v1/orgs/a/webhooks/w {"active":false}` {
		t.Errorf("%v %q", err, seen)
	}
}
