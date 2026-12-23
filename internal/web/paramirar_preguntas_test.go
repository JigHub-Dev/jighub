package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

func TestResponderDesdeParaMirar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := e.q.GetUserByHandle(ctx, "ana")
	c := conv.New(e.pool(t), e.q)
	svc := issues.New(e.pool(t), e.q, c, labels.New(e.q, c))
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jig"}
	x, err := svc.Ask(ctx, cp, issues.Taker{Actor: conv.User(ana.ID, "ana"), Owner: ana.ID, Agent: "claude-1"},
		issues.AskInput{Text: "¿Borro la tabla?", Options: []string{"sí", "no"}})
	if err != nil {
		t.Fatal(err)
	}
	action := "/equipo/jig/preguntas/" + x.ID.String()
	page := body(e.get(t, "/para-mirar?tipo=pregunta"))
	for _, want := range []string{`action="` + action + `"`, `name="volver" value="/para-mirar?tipo=pregunta"`, `name="opcion" value="1"`, "data-responder"} {
		if !strings.Contains(page, want) {
			t.Fatalf("la vista previa no trae %q", want)
		}
	}
	// Desde otro sitio no entra, aunque la sesión viaje.
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+action, strings.NewReader("opcion=1"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://otro.example")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if got, err := svc.Question(ctx, cp, x.ID); w.Code != http.StatusForbidden || err != nil || got.State != issues.QuestionWaiting {
		t.Fatalf("de otro origen: %d %+v %v", w.Code, got, err)
	}
	w = e.postForm(t, action, url.Values{"opcion": {"2"}, "volver": {"/para-mirar?tipo=pregunta"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/para-mirar?tipo=pregunta" {
		t.Fatalf("responder: %d %q", w.Code, w.Header().Get("Location"))
	}
	if got, err := svc.Question(ctx, cp, x.ID); err != nil || got.State != issues.QuestionAnswered || got.Answer != "no" || got.AnsweredBy != "ana" {
		t.Fatalf("respuesta: %+v %v", got, err)
	}
	if strings.Contains(body(e.get(t, "/para-mirar")), `action="`+action+`"`) {
		t.Error("contestada, el formulario ya no sale")
	}
	// «volver» no lleva a otro sitio.
	w = e.postForm(t, action, url.Values{"respuesta": {"sí"}, "volver": {"https://otro.example/para-mirar"}})
	if to := w.Header().Get("Location"); strings.Contains(to, "otro.example") {
		t.Errorf("redirige fuera: %q", to)
	}
}
