package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// Las herramientas de mi_acceso.go en la tabla de permisos_test.go: no escribe nada.
func init() {
	h := herramientas["my_work"]
	h.args = []map[string]any{{}, {"project": "a/b"}}
	herramientas["my_access"] = h
}

func TestMiAccesoPorMCP(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/user":         `{"handle":"bot","kind":"agent","responsible":{"handle":"ana"},"token":{"name":"portátil","permissions":["project.read","user.read"],"project_ids":["p1","p2"],"expires_at":"2099-01-01T00:00:00Z"}}`,
		"GET /api/v1/projects":     `{"data":[{"id":"p1","org":"acme","slug":"tienda"}]}`,
		"GET /api/v1/rate_limit":   `{"resources":{"core":{"limit":600,"remaining":599,"reset":0}}}`,
		"GET /api/v1/projects/a/b": `{"visibility":"private","role":"contributor","can":["project.read"]}`,
	}, &seen)
	out, err := s.myAccess(ctx, myAccessIn{Project: "a/b"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Eres @bot (agente), a cargo de @ana", "Credencial «portátil», vence el 2099-01-01", "- project.read: ", "- acme/tienda", "- id p2",
		"quedan 599 de 600", "En a/b (private [privado]), rol Contribuidor", "No puedes: project.comment"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if !slices.Contains(seen, "GET /api/v1/rate_limit") {
		t.Errorf("peticiones: %v", seen)
	}
}

// Sin user.read sale lo demás, y el rechazo de la API dice cómo pedirlo.
func TestMiAccesoSinUserRead(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/user" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"A tu token le falta el permiso user.read. Vuelve a autorizar la aplicación y marca ese permiso."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"resources":{"core":{"limit":600,"remaining":10,"reset":0}}}`)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	out, err := s.myAccess(ctx, myAccessIn{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Entraste con un token personal", "marca ese permiso", "quedan 10 de 600"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if _, err := s.myAccess(ctx, myAccessIn{Project: "no-es-un-proyecto"}); err == nil {
		t.Error("un proyecto mal escrito pasa")
	}
}
