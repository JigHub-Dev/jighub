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
)

// «Si nadie contesta antes de X, haré esto»: al vencer no hay respuesta ni aprobación, la persona lo ve y lo corrige, y el
// agente no puede darlo por visto ni contestarlo.
func TestPreguntaConPlazoNoApruebaYSeCorrige(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	now := time.Now()
	e.svc.Now = func() time.Time { return now }

	for name, c := range map[string]struct {
		in   issues.AskInput
		want error
	}{
		"plazo sin anunciar nada": {issues.AskInput{Text: "¿?", Wait: time.Hour}, issues.ErrQuestionWait},
		"plazo demasiado corto":   {issues.AskInput{Text: "¿?", IfNoAnswer: "sigo", Wait: time.Minute}, issues.ErrQuestionWait},
		"plazo negativo":          {issues.AskInput{Text: "¿?", IfNoAnswer: "sigo", Wait: -time.Minute}, issues.ErrQuestionWait},
		"anuncio enorme":          {issues.AskInput{Text: "¿?", IfNoAnswer: strings.Repeat("a", issues.QuestionMaxFallback+1)}, issues.ErrQuestionElse},
	} {
		if _, err := e.svc.Ask(ctx, e.cp, e.taker(t, "uno"), c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	x := e.ask(t, "uno", issues.AskInput{Text: "¿Postgres o SQLite?", Options: []string{"Postgres", "SQLite"},
		IfNoAnswer: "uso Postgres", Wait: 30 * time.Minute})
	if d := x.ExpiresAt.Sub(now); d != 30*time.Minute {
		t.Fatalf("plazo propio: %v", d)
	}
	var body string
	if err := e.pool.QueryRow(ctx, "SELECT body FROM notifications WHERE kind = 'pregunta'").Scan(&body); err != nil || !strings.Contains(body, "uso Postgres") {
		t.Fatalf("el aviso no dice qué hará: %q %v", body, err)
	}

	now = now.Add(31 * time.Minute)
	got, err := e.svc.Question(ctx, e.cp, x.ID)
	if err != nil || got.State != issues.QuestionExpired || !got.Proceeded() || got.Answer != "" || got.AnsweredBy != "" || !got.ReviewedAt.IsZero() {
		t.Fatalf("vencida: %+v %v", got, err)
	}
	var title, detail string
	if err := e.pool.QueryRow(ctx, "SELECT title, detail::text FROM notifications WHERE kind = 'pregunta' AND state = 'nueva'").Scan(&title, &detail); err != nil {
		t.Fatalf("el aviso tenía que volver como nuevo: %v", err)
	}
	if !strings.Contains(title, "siguió sin tu respuesta") || strings.Contains(detail, "opciones") {
		t.Errorf("aviso al vencer: %q %s", title, detail)
	}
	if err := e.svc.WithdrawQuestion(ctx, e.cp, x.ID, e.ana.ID, "uno"); !errors.Is(err, issues.ErrQuestionClosed) {
		t.Errorf("el agente no la esconde retirándola: %v", err)
	}

	for name, a := range map[string]issues.Answerer{
		"un agente, aunque gestione": {User: e.ana.ID, Manages: true},
		"otra persona sin permiso":   {User: uuid.New(), Human: true},
	} {
		if err := e.svc.ReviewQuestion(ctx, e.cp, x.ID, a); !errors.Is(err, issues.ErrNotAnswerer) {
			t.Errorf("%s la da por vista: %v", name, err)
		}
		if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, a, 1, ""); !errors.Is(err, issues.ErrNotAnswerer) {
			t.Errorf("%s la corrige: %v", name, err)
		}
	}

	ana := issues.Answerer{User: e.ana.ID, Human: true}
	if err := e.svc.ReviewQuestion(ctx, e.cp, x.ID, ana); err != nil {
		t.Fatal(err)
	}
	if e.notices(t, "abierto") != 0 {
		t.Error("vista, el aviso sigue abierto")
	}
	if err := e.svc.ReviewQuestion(ctx, e.cp, x.ID, ana); !errors.Is(err, issues.ErrQuestionClosed) {
		t.Errorf("verla dos veces: %v", err)
	}
	if got, err = e.svc.Question(ctx, e.cp, x.ID); err != nil || got.State != issues.QuestionExpired || got.Answer != "" || got.ReviewedAt.IsZero() {
		t.Fatalf("vista no es respondida: %+v %v", got, err)
	}
	if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, ana, 2, "mejor así"); err != nil {
		t.Fatalf("corregir después: %v", err)
	}
	got, err = e.svc.Question(ctx, e.cp, x.ID)
	if err != nil || got.State != issues.QuestionExpired || got.Answer != "SQLite\nmejor así" || got.AnsweredBy != "ana" {
		t.Fatalf("corregida: %+v %v", got, err)
	}
	if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, ana, 1, ""); !errors.Is(err, issues.ErrQuestionClosed) {
		t.Errorf("corregir dos veces: %v", err)
	}
}

// Sin nada anunciado, vencer sigue como siempre: el aviso se apaga y ya no se contesta.
func TestPreguntaSinAnuncioNoSeCorrige(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	x := e.ask(t, "uno", issues.AskInput{Text: "¿Sigo?"})
	now = now.Add(issues.QuestionTTL + time.Minute)
	err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, issues.Answerer{User: e.ana.ID, Human: true}, 0, "sí")
	if !errors.Is(err, issues.ErrQuestionClosed) || e.notices(t, "abierto") != 0 {
		t.Fatalf("vencida sin anuncio: %v", err)
	}
}

// La corrección llega al agente que preguntó, dicha como lo que es.
func TestLaCorreccionLlegaAlAgente(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	tk, err := e.svc.QueueTaker(ctx, conv.Actor{Kind: "agent", UserID: &e.bot.ID, Name: "robot"}, e.ana.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	x, err := e.svc.Ask(ctx, e.cp, tk, issues.AskInput{Text: "¿Postgres?", IfNoAnswer: "sí"})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(issues.QuestionTTL + time.Minute)
	if err := e.svc.AnswerQuestion(ctx, e.cp, x.ID, issues.Answerer{User: e.ana.ID, Human: true}, 0, "no"); err != nil {
		t.Fatal(err)
	}
	var title string
	if err := e.pool.QueryRow(ctx, "SELECT title FROM notifications WHERE kind = 'pregunta' AND user_id = $1 AND state <> 'hecha'", e.bot.ID).Scan(&title); err != nil || title != "Corrigen lo que hiciste sin respuesta: no" {
		t.Fatalf("aviso al agente: %q %v", title, err)
	}
}
