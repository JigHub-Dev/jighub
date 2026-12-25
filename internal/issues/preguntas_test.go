package issues_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/tope"
)

func (e env) ask(t *testing.T, name string, in issues.AskInput) issues.Question {
	t.Helper()
	x, err := e.svc.Ask(context.Background(), e.cp, e.taker(t, name), in)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func (e env) notices(t *testing.T, state string) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM notifications WHERE kind = 'pregunta' AND (state = 'hecha') = ($1 = 'hecha')", state).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestQuestionOnlyAPersonWithRightsAnswers(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	x := e.ask(t, "uno", issues.AskInput{Text: "¿Postgres o SQLite?", Options: []string{"Postgres", "SQLite"}})
	if e.notices(t, "abierto") != 1 {
		t.Fatal("falta el aviso al responsable")
	}
	other := uuid.New()
	for name, a := range map[string]issues.Answerer{
		"un agente, aunque gestione": {User: e.ana.ID, Manages: true},
		"otra persona sin permiso":   {User: other, Human: true},
		"nadie":                      {Human: true, Manages: true},
	} {
		if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, a, 1, ""); !errors.Is(err, issues.ErrNotAnswerer) {
			t.Errorf("%s: %v", name, err)
		}
	}
	ana := issues.Answerer{User: e.ana.ID, Human: true}
	if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, ana, 3, ""); !errors.Is(err, issues.ErrAnswerText) {
		t.Fatalf("opción que no existe: %v", err)
	}
	if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, ana, 1, "el de la instalación"); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Question(ctx, e.cp, x.ID)
	if err != nil || got.State != issues.QuestionAnswered || got.Answer != "Postgres\nel de la instalación" || got.AnsweredBy != "ana" {
		t.Fatalf("respondida: %+v %v", got, err)
	}
	if e.notices(t, "abierto") != 0 {
		t.Error("el aviso sigue abierto")
	}
	if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, ana, 2, ""); !errors.Is(err, issues.ErrQuestionClosed) {
		t.Errorf("responder dos veces: %v", err)
	}
	if err := e.svc.WithdrawQuestion(ctx, e.cp, x.ID, other, ""); !errors.Is(err, issues.ErrNotAsker) {
		t.Errorf("retirar lo de otro: %v", err)
	}
}

func TestQuestionLimitsTextAndExpiry(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	for name, in := range map[string]issues.AskInput{
		"vacía":          {Text: " \n "},
		"larga":          {Text: strings.Repeat("a", issues.QuestionMaxText+1)},
		"una opción":     {Text: "¿?", Options: []string{"sí"}},
		"cinco opciones": {Text: "¿?", Options: []string{"1", "2", "3", "4", "5"}},
		"repetidas":      {Text: "¿?", Options: []string{"sí", "sí"}},
	} {
		if _, err := e.svc.Ask(ctx, e.cp, e.taker(t, "uno"), in); err == nil {
			t.Errorf("se aceptó %s", name)
		}
	}
	x := e.ask(t, "uno", issues.AskInput{Text: "a\u202eb <b>c</b>"})
	if !x.Hidden || strings.ContainsRune(x.Text, '\u202e') {
		t.Errorf("texto oculto: %q %v", x.Text, x.Hidden)
	}
	for range issues.QuestionsPerAgent - 1 {
		e.ask(t, "uno", issues.AskInput{Text: "¿otra?"})
	}
	if _, err := e.svc.Ask(ctx, e.cp, e.taker(t, "uno"), issues.AskInput{Text: "¿y otra?"}); !errors.Is(err, issues.ErrQuestionLimit) {
		t.Fatalf("tope por agente: %v", err)
	}
	now = now.Add(issues.QuestionTTL + time.Second)
	got, err := e.svc.Question(ctx, e.cp, x.ID)
	if err != nil || got.State != issues.QuestionExpired {
		t.Fatalf("caducada: %+v %v", got, err)
	}
	if e.notices(t, "abierto") != 0 {
		t.Error("lo caducado sigue avisando")
	}
}

func TestQuestionKeepsTheQueuedIssue(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	e.queued(t, 1)
	if e.take(t, "uno") == nil {
		t.Fatal("no tomó")
	}
	x := e.ask(t, "uno", issues.AskInput{Text: "¿Sigo?", Issue: 1, Blocked: true})
	now = now.Add(issues.QueueLease + time.Hour)
	if e.take(t, "dos") != nil {
		t.Fatal("otro se llevó un issue que espera respuesta")
	}
	// Renovar no acorta lo alargado.
	if _, err := e.svc.RenewTaken(ctx, e.cp, 1, e.taker(t, "uno")); err != nil {
		t.Fatal(err)
	}
	now = now.Add(issues.QueueLease + time.Hour)
	if e.take(t, "dos") != nil {
		t.Fatal("renovar acortó el plazo")
	}
	if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, issues.Answerer{User: e.ana.ID, Human: true}, 0, "sí"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(issues.QueueLease + time.Minute)
	if e.take(t, "dos") == nil {
		t.Fatal("respondida, el plazo tenía que volver al de siempre")
	}
}

func TestElTopeDePreguntasDelDiaDiceCuandoVuelve(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	for range issues.QuestionsPerDayOwner {
		x := e.ask(t, "uno", issues.AskInput{Text: "¿otra?"})
		if err := e.svc.WithdrawQuestion(ctx, e.cp, x.ID, e.ana.ID, "uno"); err != nil {
			t.Fatal(err)
		}
	}
	_, err := e.svc.Ask(ctx, e.cp, e.taker(t, "uno"), issues.AskInput{Text: "¿y otra?"})
	if d := tope.RetryIn(err); !errors.Is(err, issues.ErrQuestionLimit) || d <= 0 || d > 24*time.Hour {
		t.Fatalf("tope del día: %v (espera %v)", err, d)
	}
}

// El agente que preguntó se entera de la respuesta en sus avisos, sin quedarse esperando.
func TestLaRespuestaLlegaAlAgenteQuePregunto(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tk, err := e.svc.QueueTaker(ctx, conv.Actor{Kind: "agent", UserID: &e.bot.ID, Name: "robot"}, e.ana.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	x, err := e.svc.Ask(ctx, e.cp, tk, issues.AskInput{Text: "¿Postgres?"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, issues.Answerer{User: e.ana.ID, Human: true}, 0, "sí"); err != nil {
		t.Fatal(err)
	}
	var title string
	if err := e.pool.QueryRow(ctx, "SELECT title FROM notifications WHERE kind = 'pregunta' AND user_id = $1 AND state <> 'hecha'", e.bot.ID).Scan(&title); err != nil || title != "Te respondieron: sí" {
		t.Fatalf("aviso al agente: %q %v", title, err)
	}
}

// Soltado con una pregunta «bloqueado» sin contestar, la cola no lo da a otro; contestada, sí, y con la respuesta.
func TestQueueWaitsForTheAnswer(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	if e.take(t, "uno") == nil {
		t.Fatal("no tomó")
	}
	x := e.ask(t, "uno", issues.AskInput{Text: "¿Sigo?", Issue: 1, Blocked: true})
	by := issues.Releaser{User: e.ana.ID, Agent: "uno", Tried: "mirarlo"}
	if err := e.svc.Release(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), by, "espero respuesta"); err != nil {
		t.Fatal(err)
	}
	if e.take(t, "dos") != nil {
		t.Fatal("otro se llevó un issue que espera respuesta")
	}
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil || len(items) != 1 || !items[0].Asking || items[0].Waiting() == "" {
		t.Fatalf("la cola dice por qué: %+v %v", items, err)
	}
	if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, issues.Answerer{User: e.ana.ID, Human: true}, 0, "sí"); err != nil {
		t.Fatal(err)
	}
	if e.take(t, "dos") == nil {
		t.Fatal("contestada, ya se reparte")
	}
	list, err := e.svc.AnswersOn(ctx, e.cp, 1)
	if err != nil || len(list) != 1 || list[0].Answer != "sí" || !strings.Contains(issues.AnswersText(list), "¿Sigo?") {
		t.Fatalf("lo contestado: %+v %v", list, err)
	}
}

// La respuesta sobre un issue se entrega aunque después haya muchas más preguntas de las que se listan.
func TestAnswersOnAnIssueSurviveManyOtherQuestions(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	n := e.create(t, e.cp, "Elegir la base")
	x := e.ask(t, "uno", issues.AskInput{Text: "¿Cuál?", Issue: n})
	if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, issues.Answerer{User: e.ana.ID, Human: true}, 0, "la de siempre"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO agent_questions (project_id, agent, owner, question, expires_at)
		SELECT $1, 'otro', $2, 'relleno', now() + interval '1 day' FROM generate_series(1, 200)`, e.proj.ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := e.svc.AnswersOn(ctx, e.cp, n); err != nil || len(list) != 1 || list[0].Answer != "la de siempre" {
		t.Fatalf("respuestas: %+v %v", list, err)
	}
}
