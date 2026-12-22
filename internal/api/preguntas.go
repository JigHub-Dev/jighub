package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/issues"
)

// Preguntas de los agentes (docs/diseno/PREGUNTAS-DE-AGENTES.md). Las ven los miembros del proyecto. Preguntar y retirar piden
// lo mismo que tomar de la cola (`project.comment` y ser miembro). No hay ruta para responder, a propósito: responde una
// persona en la web, así ningún token —tampoco el de una persona, en manos de su agente— puede contestarse.

func (a *API) registerQuestions(b string) {
	a.handle("GET "+b+"/questions", a.need(a.questionList))
	a.handle("POST "+b+"/questions", a.need(a.questionAsk))
	a.handle("GET "+b+"/questions/{id}", a.need(a.questionGet))
	a.handle("DELETE "+b+"/questions/{id}", a.need(a.questionWithdraw))
}

type questionJSON struct {
	ID         string     `json:"id"`
	Agent      string     `json:"agent"`
	Question   string     `json:"question"`
	Options    []string   `json:"options"`
	Issue      int        `json:"issue,omitempty"`
	Path       string     `json:"path,omitempty"`
	Blocked    bool       `json:"blocked"`               // el agente está parado por ella
	HiddenText bool       `json:"hidden_text,omitempty"` // se quitó texto oculto
	State      string     `json:"state"`                 // waiting | answered | withdrawn | expired
	Answer     string     `json:"answer,omitempty"`
	AnsweredBy string     `json:"answered_by,omitempty"` // la persona que respondió
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	ClosedAt   *time.Time `json:"closed_at,omitempty"`
	// RetryAfter: segundos que hay que esperar antes de volver a preguntar; solo mientras espera.
	RetryAfter int    `json:"retry_after_seconds,omitempty"`
	URL        string `json:"url,omitempty"`
}

type questionIn struct {
	// Agent es el nombre con que trabajas (JIG_AGENT). Con un token de agente sobra.
	Agent    string   `json:"agent,omitempty"`
	Question string   `json:"question"`          // hasta 1000 caracteres, texto sin formato
	Options  []string `json:"options,omitempty"` // de 2 a 4, o ninguna
	Issue    int      `json:"issue,omitempty"`
	Path     string   `json:"path,omitempty"`
	Blocked  bool     `json:"blocked,omitempty"`
}

// retryAfter espacia las consultas cuanto más lleva esperando la pregunta.
func retryAfter(q issues.Question, now time.Time) int {
	if q.State != issues.QuestionWaiting {
		return 0
	}
	switch age := now.Sub(q.CreatedAt); {
	case age < 10*time.Minute:
		return 60
	case age < time.Hour:
		return 300
	}
	return 900
}

func questionView(q issues.Question, base string) questionJSON {
	j := questionJSON{ID: q.ID.String(), Agent: q.Agent, Question: q.Text, Options: q.Options, Issue: q.Issue, Path: q.Path, Blocked: q.Blocked,
		HiddenText: q.Hidden, State: q.State, Answer: q.Answer, AnsweredBy: q.AnsweredBy, CreatedAt: q.CreatedAt, ExpiresAt: q.ExpiresAt,
		RetryAfter: retryAfter(q, time.Now()), URL: base + "/preguntas#p-" + q.ID.String()}
	if j.Options == nil {
		j.Options = []string{}
	}
	if !q.ClosedAt.IsZero() {
		at := q.ClosedAt
		j.ClosedAt = &at
	}
	return j
}

func (a *API) failQuestion(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, issues.ErrQuestionText), errors.Is(err, issues.ErrQuestionOptions), errors.Is(err, issues.ErrQuestionPath):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, issues.ErrQuestionLimit):
		fail(w, http.StatusConflict, "question_limit", err.Error())
	case errors.Is(err, issues.ErrNoQuestion):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, issues.ErrNotAsker):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, issues.ErrQuestionClosed):
		fail(w, http.StatusConflict, "conflict", err.Error())
	default:
		a.failQueue(w, err)
	}
}

func (a *API) questionAsk(w http.ResponseWriter, r *http.Request, c caller) {
	r, org, p, cp, good := a.queueWorker(w, r, c)
	if !good {
		return
	}
	var in questionIn
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	t, err := a.iss.Issues.QueueTaker(ctx, c.convActor(), c.payer, in.Agent)
	if err != nil {
		a.failQuestion(w, err)
		return
	}
	q, err := a.iss.Issues.Ask(ctx, cp, t, issues.AskInput{Text: in.Question, Options: in.Options, Issue: in.Issue, Path: in.Path, Blocked: in.Blocked})
	if err != nil {
		a.failQuestion(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(questionView(q, a.base(org, p)))
}

func (a *API) questionList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.queueFor(w, r, c)
	if !good {
		return
	}
	items, err := a.iss.Issues.Questions(r.Context(), cp, strings.TrimSpace(r.URL.Query().Get("agent")))
	if err != nil {
		a.failQuestion(w, err)
		return
	}
	base := a.base(org, p)
	out := make([]questionJSON, len(items))
	for k, q := range items {
		out[k] = questionView(q, base)
	}
	if page, good := paginate(w, r, out, func(q questionJSON) string { return q.ID }, seqKey); good {
		ok(w, page)
	}
}

// questionID lee la pregunta de la ruta.
func (a *API) questionID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", issues.ErrNoQuestion.Error())
	}
	return id, err == nil
}

func (a *API) questionGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.queueFor(w, r, c)
	if !good {
		return
	}
	id, good := a.questionID(w, r)
	if !good {
		return
	}
	q, err := a.iss.Issues.Question(r.Context(), cp, id)
	if err != nil {
		a.failQuestion(w, err)
		return
	}
	ok(w, questionView(q, a.base(org, p)))
}

func (a *API) questionWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, _, cp, good := a.queueWorker(w, r, c)
	if !good {
		return
	}
	id, good := a.questionID(w, r)
	if !good {
		return
	}
	agent := strings.TrimSpace(r.URL.Query().Get("agent"))
	if c.actor.Kind == "agent" {
		agent = c.actor.Handle
	}
	if err := a.iss.Issues.WithdrawQuestion(r.Context(), cp, id, c.actor.ID, agent); err != nil {
		a.failQuestion(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
