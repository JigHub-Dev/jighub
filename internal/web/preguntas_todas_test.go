package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// «/preguntas» junta lo que quien mira puede contestar, se contesta desde ahí y no enseña nada a quien no es miembro.
func TestAllQuestionsPageAnswersAndHidesFromOutsiders(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ana := mustUser(t, e, "ana")
	c := conv.New(e.pool(t), e.q)
	svc := issues.New(e.pool(t), e.q, c, labels.New(e.q, c))
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jig"}
	x, err := svc.Ask(ctx, cp, issues.Taker{Actor: conv.User(ana.ID, "ana"), Owner: ana.ID, Agent: "claude-1"}, issues.AskInput{Text: "¿sigo con la migración?"})
	if err != nil {
		t.Fatal(err)
	}
	answer := "/equipo/jig/preguntas/" + x.ID.String()
	expect(t, e.get(t, "/preguntas"), 200, "¿sigo con la migración?", "De tus agentes", "equipo/jig", answer)

	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, eva.ID)
	if page := expect(t, e.get(t, "/preguntas"), 200, "Nadie espera respuesta"); strings.Contains(page, "migración") {
		t.Error("quien no es miembro ve la pregunta")
	}

	e.sessionFor(t, ana.ID)
	w := e.postForm(t, answer, url.Values{"respuesta": {"sí"}, "volver": {"/preguntas"}})
	if w.Code != 303 || w.Header().Get("Location") != "/preguntas" {
		t.Fatalf("tras responder: %d %q", w.Code, w.Header().Get("Location"))
	}
	got, err := svc.Question(ctx, cp, x.ID)
	if err != nil || got.State != issues.QuestionAnswered {
		t.Fatalf("respuesta: %+v %v", got, err)
	}
	expect(t, e.get(t, "/preguntas"), 200, "Nadie espera respuesta")
}
