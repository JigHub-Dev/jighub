package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// El plazo y los topes de las preguntas los cambia quien tiene los ajustes del proyecto.
func TestAjustesDePreguntas(t *testing.T) {
	e := newEnv(t)
	const page = "/equipo/jig/ajustes/preguntas"
	ctx := context.Background()
	rows := func() (n int) {
		if err := e.pl.QueryRow(ctx, "SELECT count(*) FROM agent_question_settings").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	form := url.Values{"horas": {"24"}, "por_agente": {"3"}, "por_responsable": {""}, "en_proyecto": {"40"}, "por_dia": {"50"}}
	if w := e.cpost(t, page, form); w.Code == http.StatusOK || rows() != 0 {
		t.Fatalf("anónimo: %d", w.Code)
	}
	e.login(t)
	org := mustOrg(t, e)
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.lectorDeJig(t, beto.ID)
	mine := e.cookie
	e.cookie = e.loginAs(t, "beto")
	if w := e.get(t, page); w.Code != http.StatusForbidden {
		t.Errorf("sin los ajustes, ver: %d", w.Code)
	}
	if w := e.cpost(t, page, form); w.Code != http.StatusSeeOther || rows() != 0 { // vuelve al proyecto con «no puedes»
		t.Errorf("sin los ajustes, guardar: %d", w.Code)
	}
	e.cookie = mine
	if w := e.get(t, page); w.Code != http.StatusOK || !strings.Contains(body(w), `value="72"`) {
		t.Fatalf("dueña: %d\n%s", w.Code, body(w))
	}
	if w := e.cpost(t, page, url.Values{"horas": {"mucho"}}); w.Code != http.StatusUnprocessableEntity || rows() != 0 {
		t.Fatalf("un plazo que no es un número: %d", w.Code)
	}
	if w := e.cpost(t, page, form); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d\n%s", w.Code, body(w))
	}
	out := body(e.get(t, page))
	// El vacío queda con el de fábrica.
	for _, want := range []string{`value="24"`, `value="3"`, `value="20"`, `value="40"`, `value="50"`} {
		if !strings.Contains(out, want) {
			t.Errorf("no enseña %s", want)
		}
	}
	if out := body(e.get(t, "/equipo/jig/preguntas")); !strings.Contains(out, "caduca a las 24 horas") {
		t.Error("la página de preguntas no dice el plazo del proyecto")
	}
}
