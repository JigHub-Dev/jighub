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

func TestQuestionsPageWhoSeesAndWhoAnswers(t *testing.T) {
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
	x, err := svc.Ask(ctx, cp, issues.Taker{Actor: conv.User(ana.ID, "ana"), Owner: ana.ID, Agent: "claude-1"}, issues.AskInput{Text: "<script>alert(1)</script> ¿sigo?"})
	if err != nil {
		t.Fatal(err)
	}
	page := body(e.get(t, "/equipo/jig/preguntas"))
	if !strings.Contains(page, "¿sigo?") || strings.Contains(page, "<script>alert") {
		t.Fatal("la pregunta no está o no salió escapada")
	}
	if !strings.Contains(body(e.get(t, "/")), "¿sigo?") {
		t.Error("falta en Inicio")
	}
	if strings.Contains(body(e.get(t, "/avisos")), "claude-1 pregunta") {
		t.Error("lo que espera no se repite en Avisos")
	}
	answer := "/equipo/jig/preguntas/" + x.ID.String()
	bot, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bot", DisplayName: "Bot"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, "UPDATE users SET kind = 'agent', responsible_user_id = $1 WHERE id = $2", ana.ID, bot.ID)
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bot.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	waiting := func(who string) {
		t.Helper()
		got, err := svc.Question(ctx, cp, x.ID)
		if err != nil || got.State != issues.QuestionWaiting {
			t.Fatalf("%s respondió: %+v %v", who, got, err)
		}
	}
	e.sessionFor(t, bot.ID)
	e.postForm(t, answer, url.Values{"respuesta": {"sí"}})
	waiting("un agente")
	e.sessionFor(t, eva.ID)
	if w := e.get(t, "/equipo/jig/preguntas"); w.Code != 404 {
		t.Errorf("quien no es miembro ve las preguntas: %d", w.Code)
	}
	e.postForm(t, answer, url.Values{"respuesta": {"sí"}})
	waiting("alguien de fuera")
	e.sessionFor(t, ana.ID)
	e.postForm(t, answer, url.Values{"respuesta": {"sí, sigue"}})
	got, err := svc.Question(ctx, cp, x.ID)
	if err != nil || got.State != issues.QuestionAnswered || got.AnsweredBy != "ana" {
		t.Fatalf("respuesta de ana: %+v %v", got, err)
	}
}
