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

// Contestar de un toque y en lote, y ver y corregir lo que un agente hizo porque nadie contestó. El enlace del correo no
// contesta al abrirlo; ni un agente ni alguien de fuera contestan o dan nada por visto.
func TestPreguntasDeUnToqueEnLoteYSinRespuesta(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ana := mustUser(t, e, "ana")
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
	c := conv.New(e.pool(t), e.q)
	svc := issues.New(e.pool(t), e.q, c, labels.New(e.q, c))
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jig"}
	ask := func(in issues.AskInput) issues.Question {
		t.Helper()
		x, err := svc.Ask(ctx, cp, issues.Taker{Actor: conv.User(ana.ID, "ana"), Owner: ana.ID, Agent: "claude-1"}, in)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	read := func(x issues.Question) issues.Question {
		t.Helper()
		got, err := svc.Question(ctx, cp, x.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	x := ask(issues.AskInput{Text: "¿Borro la tabla?", Options: []string{"sí", "no"}, IfNoAnswer: "la dejo como está"})
	y := ask(issues.AskInput{Text: "¿Subo la versión?"})
	answer := "/equipo/jig/preguntas/" + x.ID.String()

	expect(t, e.get(t, "/preguntas"), 200, "dice que hará esto", "la dejo como está", `name="opcion" value="1"`, "varias=1")
	expect(t, e.get(t, "/equipo/jig/preguntas?contestar="+x.ID.String()+"&opcion=2"), 200, "Elegiste «no»")
	if got := read(x); got.State != issues.QuestionWaiting {
		t.Fatalf("abrir el enlace del correo no contesta: %+v", got)
	}

	batch := url.Values{"q": {x.ID.String(), y.ID.String()}, "proyecto-" + x.ID.String(): {p.ID.String()},
		"proyecto-" + y.ID.String(): {p.ID.String()}, "respuesta-" + y.ID.String(): {"sí, súbela"}}
	expect(t, e.get(t, "/preguntas?varias=1"), 200, `name="opcion-`+x.ID.String()+`"`, `name="respuesta-`+y.ID.String()+`"`)
	for _, who := range []store.User{bot, eva} {
		e.sessionFor(t, who.ID)
		e.postForm(t, "/preguntas", batch)
		if got := read(y); got.State != issues.QuestionWaiting {
			t.Fatalf("%s contestó en lote: %+v", who.Handle, got)
		}
	}
	e.sessionFor(t, ana.ID)
	if w := e.postForm(t, "/preguntas", batch); w.Code != 303 || w.Header().Get("Location") != "/preguntas" {
		t.Fatalf("lote: %d %q", w.Code, w.Header().Get("Location"))
	}
	if got := read(y); got.State != issues.QuestionAnswered || got.Answer != "sí, súbela" || got.AnsweredBy != "ana" {
		t.Fatalf("lote: %+v", got)
	}
	if got := read(x); got.State != issues.QuestionWaiting {
		t.Fatalf("la que se dejó en blanco sigue esperando: %+v", got)
	}

	e.sql(t, "UPDATE agent_questions SET expires_at = now() - interval '1 minute' WHERE id = $1", x.ID)
	expect(t, e.get(t, "/equipo/jig/preguntas"), 200, "Siguieron sin tu respuesta", "siguió con lo anunciado", "Está bien así")
	expect(t, e.get(t, "/preguntas"), 200, "Siguieron sin tu respuesta", "la dejo como está")
	expect(t, e.get(t, "/por-revisar?de=todo"), 200, "Siguió con: la dejo como está")

	for _, who := range []store.User{bot, eva} {
		e.sessionFor(t, who.ID)
		e.postForm(t, answer, url.Values{"visto": {"si"}})
		e.postForm(t, answer, url.Values{"opcion": {"1"}})
		if got := read(x); got.Answer != "" || !got.ReviewedAt.IsZero() {
			t.Fatalf("%s tocó la vencida: %+v", who.Handle, got)
		}
	}
	e.sessionFor(t, ana.ID)
	e.postForm(t, answer, url.Values{"visto": {"si"}})
	if got := read(x); got.ReviewedAt.IsZero() || got.Answer != "" || got.State != issues.QuestionExpired {
		t.Fatalf("vista: %+v", got)
	}
	if page := body(e.get(t, "/por-revisar?de=todo")); strings.Contains(page, "Siguió con:") {
		t.Error("vista, ya no espera")
	}
	e.postForm(t, answer, url.Values{"opcion": {"1"}})
	if got := read(x); got.State != issues.QuestionExpired || got.Answer != "sí" || got.AnsweredBy != "ana" {
		t.Fatalf("corregida: %+v", got)
	}
}
