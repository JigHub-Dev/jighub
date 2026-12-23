package issues_test

import (
	"context"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

func TestQueryDeRespuesta(t *testing.T) {
	for in, want := range map[string]string{
		"sin:respuesta": "sin:respuesta", "no:response": "sin:respuesta", "respuesta:ninguna": "sin:respuesta",
		"respuesta:del-autor": "respuesta:del-autor", "response:author": "respuesta:del-autor",
	} {
		if got := issues.ParseQuery(in).String(); got != want {
			t.Errorf("%q = %q, quería %q", in, got, want)
		}
	}
	if q := issues.ParseQuery("respuesta:quizá"); q.Response != "" || q.Text != "respuesta:quizá" {
		t.Errorf("lo que no se entiende queda como texto: %+v", q)
	}
}

func TestColaDeTriaje(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana, bot := conv.User(e.ana.ID, "ana"), conv.User(e.bot.ID, "robot")
	for _, title := range []string{"nadie contesta", "solo habla quien lo abrió", "contestado", "vuelve a escribir"} {
		if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	say := func(n int, who conv.Actor, body string) {
		t.Helper()
		if _, err := e.conv.AddComment(ctx, issues.Subject(e.cp, n), who, conv.CommentInput{Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	say(2, ana, "¿alguien?")
	say(3, bot, "lo miro")
	say(4, bot, "lo miro")
	say(4, ana, "sigue igual")
	numbers := func(q string) []int {
		t.Helper()
		found, total, err := e.svc.ProjectPage(ctx, e.cp, issues.ParseQuery(q), 0, 20)
		if err != nil || total != len(found) {
			t.Fatalf("%q: %d %d %v", q, total, len(found), err)
		}
		var out []int
		for _, i := range found {
			out = append(out, i.Number)
		}
		return out
	}
	if got := numbers("is:open sin:respuesta orden:antiguos"); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("sin respuesta = %v", got)
	}
	if got := numbers("is:open respuesta:del-autor"); len(got) != 1 || got[0] != 4 {
		t.Errorf("del autor = %v", got)
	}
}
