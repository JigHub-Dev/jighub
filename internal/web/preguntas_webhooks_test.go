package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/secret"
	"jighub/internal/store"
)

// Por las rutas reales: un agente pregunta por la API y una persona responde en la web; el webhook que las marcó recibe las dos
// y el de «Todos los eventos», ninguna.
func TestWebhookDePreguntaHechaYRespondida(t *testing.T) {
	e := newHookEnv(t)
	e.login(t)
	e.srv.Webhooks().Inline = true
	ctx := context.Background()
	all, marked := newE2ERecv(t), newE2ERecv(t)
	for _, h := range []struct {
		r    *e2eRecv
		form url.Values
	}{
		{all, url.Values{"nombre": {"todo"}, "formato": {"json"}, "alcance": {"todos"}}},
		{marked, url.Values{"nombre": {"preguntas"}, "formato": {"json"}, "alcance": {"elegir"}, "aparte": {"question.asked", "question.answered"}}},
	} {
		h.form.Set("url", h.r.srv.URL+"/hook")
		h.r.setSecret(e2eSecretRe.FindString(expect(t, e.cpost(t, "/equipo/jig/ajustes/webhooks", h.form), 200, "whsec_")))
	}
	ana := mustUser(t, e, "ana")
	token := secret.New("jh_pat_", 40)
	if _, err := e.q.CreateToken(ctx, store.CreateTokenParams{UserID: ana.ID, Name: "t", Prefix: token[:12], TokenHash: secret.Hash(token),
		Permissions: []string{"project.read", "project.comment"}, CreatedBy: &ana.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, origin+"/api/v1/projects/equipo/jig/questions",
		strings.NewReader(`{"agent":"claude-1","question":"TEXTO-RESERVADO","blocked":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("preguntar: %d %s", w.Code, body(w))
	}
	asked := marked.take(t, "question.asked")
	id := dataStr(t, asked, "id")
	if id == "" || dataStr(t, asked, "agent") != "claude-1" || asked.Data["blocked"] != true {
		t.Fatalf("question.asked: %v", asked.Data)
	}
	if w := e.postForm(t, "/equipo/jig/preguntas/"+id, url.Values{"respuesta": {"RESPUESTA-RESERVADA"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("responder: %d %s", w.Code, body(w))
	}
	answered := marked.take(t, "question.answered")
	if dataStr(t, answered, "answered_by") != "ana" || dataStr(t, answered, "state") != "answered" {
		t.Fatalf("question.answered: %v", answered.Data)
	}
	for _, env := range marked.got {
		for k, v := range env.Data {
			if s, _ := v.(string); strings.Contains(s, "RESERVAD") {
				t.Errorf("%s: %s lleva lo escrito", env.Type, k)
			}
		}
	}
	if all.count("question.asked")+all.count("question.answered") != 0 {
		t.Error("«Todos los eventos» recibió preguntas")
	}
}
