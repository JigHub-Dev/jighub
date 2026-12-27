package proposals_test

// Los avisos de una contribución de fuera: a cada parte en su idioma, un «pido cambios» que un comentario no tapa y, en «lo
// que espera por mí», a quién le toca mover.

import (
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/esperapormi"
	"jighub/internal/porrevisar"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func TestOutsideContributionNotices(t *testing.T) {
	e := newAvisosEnv(t)
	if err := e.q.SetUserLanguage(e.ctx, store.SetUserLanguageParams{ID: e.owner.ID, Language: "en"}); err != nil {
		t.Fatal(err)
	}
	readme := func(s string) proposals.Input {
		return proposals.Input{Title: "Cambia el README", Files: []proposals.FileInput{{Path: "README.md", Content: []byte(s)}}}
	}
	pr, err := e.svc.Create(e.ctx, e.p, e.ana, readme("# app\n\nhola\n"))
	if err != nil {
		t.Fatal(err)
	}
	// Quien aprueba lo lee en su idioma.
	in := e.inbox(t, e.owner)
	if len(in) != 1 || in[0].Title != "@ana proposes: Cambia el README" || in[0].Body != "1 file, +2 −0" {
		t.Fatalf("aviso en inglés: %+v", in)
	}

	desk := esperapormi.Service{Service: porrevisar.Service{Q: e.q, Props: e.svc, Authz: authz.New(e.q)}}
	waiting := func(u store.User) []string {
		t.Helper()
		l, err := desk.Waiting(e.ctx, authz.ActorOf(u), []store.Project{e.p}, esperapormi.Request{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range l.Items {
			out = append(out, x.Kind)
		}
		return out
	}
	if got := waiting(e.ana); len(got) != 0 {
		t.Fatalf("recién abierta no espera por la autora: %v", got)
	}

	if _, err := e.svc.SubmitVerdict(e.ctx, e.p, e.owner, pr.Number, proposals.VerdictInput{Version: 1, Verdict: proposals.VerdictChanges,
		Body: "Explica el saludo", Actor: authz.ActorOf(e.owner)}); err != nil {
		t.Fatal(err)
	}
	if got := waiting(e.ana); len(got) != 1 || got[0] != esperapormi.KindFix {
		t.Fatalf("con cambios pedidos le toca a la autora: %v", got)
	}
	// Un comentario después no se suma al «pide cambios»: queda cada uno con su texto.
	e.comment(t, pr, e.owner, "Y el título")
	e.comment(t, pr, e.owner, "Y la primera línea")
	in = e.inbox(t, e.ana)
	var titles []string
	for _, r := range in {
		titles = append(titles, r.Title)
	}
	if len(in) != 2 || !strings.Contains(strings.Join(titles, "|"), "pide cambios") || !strings.Contains(strings.Join(titles, "|"), "comentó") {
		t.Fatalf("avisos de la autora: %v", titles)
	}

	// Con la versión nueva la pelota vuelve a quien pidió los cambios.
	up := readme("# app\n\nhola, con motivo\n")
	if _, err := e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, up); err != nil {
		t.Fatal(err)
	}
	if got := waiting(e.ana); len(got) != 0 {
		t.Fatalf("tras subir la versión ya no espera por la autora: %v", got)
	}
	if got := waiting(e.owner); len(got) != 1 || got[0] != porrevisar.KindVeto {
		t.Fatalf("le toca volver a revisar: %v", got)
	}
	// Lo que se le pidió queda hecho: no sigue pendiente en sus avisos.
	if n := dbtest.Avisos(t, e.q, e.ana.ID); n != 0 {
		t.Fatalf("la autora aún tiene %d avisos pendientes", n)
	}

	// Una respuesta en el hilo de quien revisa le llega una vez, como respuesta.
	sub := proposals.Subject(e.svc.Project(e.ctx, e.p), pr.Number)
	root, err := e.cs.AddComment(e.ctx, sub, conv.User(e.owner.ID, e.owner.Handle), conv.CommentInput{Body: "¿Y esto?"})
	if err != nil {
		t.Fatal(err)
	}
	before := len(e.inbox(t, e.owner))
	reply, err := e.cs.AddComment(e.ctx, sub, conv.User(e.ana.ID, e.ana.Handle), conv.CommentInput{Body: "Por esto", ThreadID: &root.ID})
	if err != nil {
		t.Fatal(err)
	}
	cur, err := e.svc.Get(e.ctx, e.p, pr.Number)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.NotifyComment(e.ctx, e.p, cur, e.ana, reply)
	told, err := e.q.CommentNoticeRecipients(e.ctx, reply.ID)
	if err != nil || len(told) != 1 {
		t.Fatalf("aviso de respuesta: %+v (%v)", told, err)
	}
	if got := len(e.inbox(t, e.owner)); got != before {
		t.Fatalf("la respuesta llegó también por los avisos de la propuesta: %d avisos, había %d", got, before)
	}
}

// Con la verificación previa en rojo le toca a quien propuso, y deja de tocarle cuando vuelve a no fallar.
func TestFailedVerificationWaitsForItsAuthor(t *testing.T) {
	e := newTrunkEnv(t)
	pr := e.propose("Guía", proposals.FileInput{Path: "docs/guia.md", Content: []byte("# Guía\n")})
	desk := esperapormi.Service{Service: porrevisar.Service{Q: e.q, Props: e.svc, Authz: authz.New(e.q)}}
	waiting := func() []esperapormi.Thing {
		t.Helper()
		l, err := desk.Waiting(e.ctx, authz.ActorOf(e.ana), []store.Project{e.p}, esperapormi.Request{})
		if err != nil {
			t.Fatal(err)
		}
		return l.Items
	}
	if got := waiting(); len(got) != 0 {
		t.Fatalf("sin fallo no espera por nadie: %+v", got)
	}
	e.tj.trunks["propuesta/1"].incident = true
	if c := e.check(pr, "verde"); c.State != "fail" {
		t.Fatalf("verde con incidente: %+v", c)
	}
	got := waiting()
	if len(got) != 1 || got[0].Kind != esperapormi.KindFailed || !got[0].Stopped || !strings.Contains(got[0].Ask, "Guía") {
		t.Fatalf("con la verificación en rojo le toca a la autora: %+v", got)
	}
	e.tj.trunks["propuesta/1"].incident = false
	e.check(pr, "verde")
	if got := waiting(); len(got) != 0 {
		t.Fatalf("ya no falla: %+v", got)
	}
}

// Quien tiene una encadenada se entera, en su idioma, de que cerraron la de abajo.
func TestStackedNoticeInItsReadersLanguage(t *testing.T) {
	e := newAvisosEnv(t)
	if err := e.q.SetUserLanguage(e.ctx, store.SetUserLanguageParams{ID: e.ana.ID, Language: "en"}); err != nil {
		t.Fatal(err)
	}
	below, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: "Abajo", Files: []proposals.FileInput{{Path: "a.txt", Content: []byte("a\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(e.ctx, e.p, e.ana, proposals.Input{Title: "Encima", On: below.Number, Files: []proposals.FileInput{{Path: "b.txt", Content: []byte("b\n")}}}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Close(e.ctx, e.p, e.owner, below.Number, "manual", ""); err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, r := range e.inbox(t, e.ana) {
		titles = append(titles, r.Title)
	}
	if !strings.Contains(strings.Join(titles, "|"), "@carmen closed the proposal below yours: #2 Encima") {
		t.Fatalf("avisos de la autora: %v", titles)
	}
}
