package webhooks_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

func TestPreguntasSoloAQuienLasMarcaYSinLoEscrito(t *testing.T) {
	for _, typ := range []string{webhooks.QuestionAsked, webhooks.QuestionAnswered} {
		if !webhooks.KnownType(typ) || !webhooks.Explicit(typ) || webhooks.NeedsLand(typ) {
			t.Fatalf("%s: tipo conocido, que se marca y sin project.land", typ)
		}
		if webhooks.Matches([]string{webhooks.Wildcard}, typ) || webhooks.Matches(webhooks.ExceptionTypes(), typ) {
			t.Fatalf("%s llega sin marcarlo", typ)
		}
	}
	e := setup(t) // proyecto público: aun así no sale nada de lo escrito
	all, marked := newRecv(200), newRecv(200)
	defer all.srv.Close()
	defer marked.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "todo", URL: all.srv.URL, Events: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "preguntas", URL: marked.srv.URL,
		Events: []string{webhooks.QuestionAsked, webhooks.QuestionAnswered}}); err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	b := webhooks.Bridge{S: e.s}
	x := issues.Question{ID: uuid.New(), Agent: "claude-1", Text: "PREGUNTA-RESERVADA", Options: []string{"OPCION-RESERVADA", "no"},
		Path: "RUTA/RESERVADA", Issue: 4, Blocked: true, State: issues.QuestionWaiting}
	b.QuestionChanged(e.ctx, conv.Project{ID: e.p.ID}, x, ana.ID)
	x.State, x.Answer = issues.QuestionAnswered, "RESPUESTA-RESERVADA"
	b.QuestionChanged(e.ctx, conv.Project{ID: e.p.ID}, x, ana.ID)
	if all.count() != 0 || marked.count() != 2 {
		t.Fatalf("entregas: %d al comodín y %d al que las marcó", all.count(), marked.count())
	}
	for _, h := range marked.hits {
		if got := compacto(h.body); strings.Contains(got, "RESERVADA") || !strings.Contains(got, "claude-1") || !strings.Contains(got, x.ID.String()) {
			t.Errorf("cuerpo: %s", got)
		}
	}
	if !strings.Contains(compacto(marked.hits[1].body), `"answered_by":"ana"`) {
		t.Errorf("falta quién respondió: %s", marked.hits[1].body)
	}
}
