package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Eliminar una pregunta: solo quien tiene los ajustes del proyecto, confirmando; se van también sus avisos y queda en la
// auditoría.
func TestPreguntaBorrarParaSiempre(t *testing.T) {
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
	x, err := svc.Ask(ctx, cp, issues.Taker{Actor: conv.User(ana.ID, "ana"), Owner: ana.ID, Agent: "claude-1"}, issues.AskInput{Text: "¿la clave hunter2 sirve?"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/equipo/jig/preguntas/" + x.ID.String() + "/borrar"
	left := `SELECT count(*) FROM agent_questions`
	notices := `SELECT count(*) FROM notifications WHERE kind = 'pregunta'`
	yes := url.Values{"confirmar": {"si"}}

	// Gestiona issues pero no los ajustes: ni se le ofrece ni puede. Fuera del proyecto, tampoco.
	carla, _ := e.conRol(t, "carla", "jig", "contributor")
	if b := body(carla.get(t, "/equipo/jig/preguntas")); strings.Contains(b, "Borrar la pregunta") {
		t.Fatal("se le ofrece a quien no puede")
	}
	eva, _ := e.account(t, "eva", "", "")
	for _, who := range []*env{carla, eva} {
		who.post(t, path, yes, nil)
		if e.cuenta(t, left) != 1 {
			t.Fatal("borró quien no podía")
		}
	}
	if w := e.post(t, path, url.Values{}, nil); w.Code != http.StatusSeeOther || e.cuenta(t, left) != 1 {
		t.Fatalf("sin confirmar: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/jig/preguntas")); !strings.Contains(b, "hunter2") || !strings.Contains(b, "Borrar la pregunta") {
		t.Fatal("la página no enseña la pregunta y cómo borrarla")
	}
	if e.cuenta(t, notices) == 0 {
		t.Fatal("la pregunta no avisó: la prueba no mira nada")
	}
	if w := e.post(t, path, yes, nil); w.Code != http.StatusSeeOther || e.cuenta(t, left) != 0 || e.cuenta(t, notices) != 0 {
		t.Fatalf("borrar: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/jig/preguntas")); strings.Contains(b, "hunter2") {
		t.Fatal("el texto sigue en la página")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'project.questions.erased' AND org_id IS NOT NULL`); n != 1 {
		t.Fatalf("auditoría: %d", n)
	}
}
