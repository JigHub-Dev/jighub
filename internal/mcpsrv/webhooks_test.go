package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// Sin permiso o con un webhook de otro, la herramienta devuelve lo que diga la API y no sale de las rutas del proyecto.
func TestWebhooksPorMCPRespetanLaAPI(t *testing.T) {
	var vista string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/ajeno/") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe ese webhook en este proyecto."}}`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"Falta project.settings."}}`)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	if _, err := s.listWebhooks(ctx, webhooksInput{Project: "a/b"}); err == nil || vista != "GET /api/v1/projects/a/b/webhooks" {
		t.Errorf("sin permiso: %v %q", err, vista)
	}
	if _, err := s.redeliverWebhook(ctx, redeliverInput{Project: "a/b", Webhook: "ajeno", Delivery: "d"}); err == nil ||
		vista != "POST /api/v1/projects/a/b/webhooks/ajeno/deliveries/d/redeliver" {
		t.Errorf("de otro: %v %q", err, vista)
	}
	vista = ""
	if _, err := s.pingWebhook(ctx, webhookInput{Project: "a/b", Webhook: ".."}); err == nil || vista != "" {
		t.Errorf("id raro: %v %q", err, vista)
	}
}

// Editar y borrar son solo de proyecto, mandan solo lo nombrado y no devuelven el secreto.
func TestEditarYBorrarWebhookPorMCP(t *testing.T) {
	var vista, cuerpo string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista, cuerpo = r.Method+" "+r.URL.Path, ""
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			cuerpo = string(b)
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"w","url":"https://ejemplo.com/x","active":false,"secret":"whsec_x"}`)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	no := false
	out, err := s.updateWebhook(ctx, updateWebhookInput{Project: "a/b", Webhook: "w", Active: &no, Labels: []string{}})
	if err != nil || vista != "PATCH /api/v1/projects/a/b/webhooks/w" || cuerpo != `{"active":false,"labels":[]}` || strings.Contains(out, "whsec_x") {
		t.Errorf("editar: %v %q %q %q", err, vista, cuerpo, out)
	}
	if _, err := s.deleteWebhook(ctx, deleteWebhookInput{Project: "a/b", Webhook: "w"}); err != nil || vista != "DELETE /api/v1/projects/a/b/webhooks/w" {
		t.Errorf("borrar: %v %q", err, vista)
	}
	vista = ""
	if _, err := s.updateWebhook(ctx, updateWebhookInput{Project: "a/b", Webhook: "w"}); err == nil || vista != "" {
		t.Errorf("sin cambios: %v %q", err, vista)
	}
	if _, err := s.deleteWebhook(ctx, deleteWebhookInput{Project: "a", Webhook: "w"}); err == nil || vista != "" {
		t.Errorf("de organización: %v %q", err, vista)
	}
}
