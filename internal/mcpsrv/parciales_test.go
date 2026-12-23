package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// partialSession contesta por «MÉTODO ruta»; lo que no esté es un 404.
func partialSession(answers map[string]string) (context.Context, *session) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, ok := answers[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			body = `{"error":{"code":"not_found","message":"No existe."}}`
		}
		_, _ = io.WriteString(w, body)
	})
	ctx := context.Background()
	return ctx, &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
}

func TestEtiquetasAMediasDicenQueQuedoHecho(t *testing.T) {
	ctx, s := partialSession(map[string]string{"DELETE /api/v1/projects/a/b/discussions/1/labels/vieja": `{}`})
	_, err := s.labelDiscussion(ctx, discussionLabelInput{Project: "a/b", Number: 1, Remove: []string{"vieja"}, Add: []string{"nueva"}})
	if err == nil || !strings.Contains(err.Error(), "No existe.") || !strings.Contains(err.Error(), "Ya quedó hecho: quitada «vieja»") {
		t.Errorf("a medias: %v", err)
	}
	// Cambiado y sin poder releer no es un fallo.
	ctx, s = partialSession(map[string]string{"PUT /api/v1/projects/a/b/discussions/1/labels/nueva": `{}`})
	out, err := s.labelDiscussion(ctx, discussionLabelInput{Project: "a/b", Number: 1, Add: []string{"nueva"}})
	if err != nil || !strings.Contains(out, "no repitas") {
		t.Errorf("sin releer: %v %q", err, out)
	}
}

func TestEnBloqueSinNingunoHechoEsUnFallo(t *testing.T) {
	const route = "POST /api/v1/projects/a/b/issues/bulk"
	in := bulkIssuesInput{Project: "a/b", Numbers: []int{1, 2}, Action: "close"}

	ctx, s := partialSession(map[string]string{route: `{"done":[],"failed":[{"number":1,"message":"Cerrado ya."}]}`})
	if _, err := s.bulkIssues(ctx, in); err == nil || !strings.Contains(err.Error(), "Falló #1: Cerrado ya.") {
		t.Errorf("ninguno: %v", err)
	}
	ctx, s = partialSession(map[string]string{route: `{"done":[2],"failed":[{"number":1,"message":"No."}]}`})
	out, err := s.bulkIssues(ctx, in)
	if err != nil || !strings.HasPrefix(out, "Fallaron 1") || !strings.Contains(out, "Cambiados: #2") {
		t.Errorf("parte: %v %q", err, out)
	}
	ctx, s = partialSession(map[string]string{route: `{}`})
	if out, err := s.bulkIssues(ctx, in); err != nil || out != "No cambió nada." {
		t.Errorf("vacío: %v %q", err, out)
	}
}

func TestCorreoDePruebaQueNoSaleEsUnFallo(t *testing.T) {
	ctx, s := partialSession(map[string]string{"POST /api/v1/instance/mail-test": `{"ok":false,"results":[{"state":"error","name":"SMTP","detail":"sin conexión"}]}`})
	if _, err := s.instanceMailTest(ctx, instanceMailTestIn{}); err == nil || !strings.Contains(err.Error(), "sin conexión") {
		t.Errorf("correo: %v", err)
	}
}

func TestEsperarSinNingunaConsultaBuenaEsUnFallo(t *testing.T) {
	broken := waitAnswer{status: http.StatusBadGateway, body: `{"error":{"code":"server_error","message":"Roto."}}`}
	// Con pausas de un minuto solo se mira una vez por llamada: nunca se llegaría a los tres fallos seguidos.
	_, s := newWaitFake(map[string][]waitAnswer{"/land-status": {broken}})
	if _, err := s.waitFor(context.Background(), waitForInput{Project: "a/b", For: "turn"}); err == nil || !strings.Contains(err.Error(), "Roto.") {
		t.Errorf("servidor roto: %v", err)
	}
	// Si antes se pudo mirar, sigue siendo «todavía no».
	_, s = newWaitFake(map[string][]waitAnswer{"/changes/3/checks": {{body: checkPending}, broken}})
	waitSays(t, s, waitForInput{For: "change", Change: 3}, "Todavía no", "la última consulta falló: Roto.")
}
