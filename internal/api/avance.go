package api

// En qué va cada agente (docs/diseno/AVANCE-DE-AGENTES.md): una línea corta que dice de sí mismo y si está atascado. La manda él,
// aquí o junto a la renovación de un issue tomado (POST …/queue/renew); la leen los miembros en GET …/swarm. Es su palabra: no
// vale como prueba de vida ni alarga nada.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
)

func (a *API) registerProgress(b string) {
	a.handle("POST "+b+"/swarm/progress", a.need(a.progressSay))
}

type progressIn struct {
	// Agent: el nombre con que trabajas, si usas el token de una persona y no mandas Jighub-Agent. Un subagente, «sesión/sub».
	Agent string `json:"agent,omitempty"`
	Doing string `json:"doing"` // una línea de hasta 100 caracteres: «probando», «voy 3 de 5»; vacía y sin `stuck`, la retira
	Stuck bool   `json:"stuck,omitempty"`
}

type agentProgressJSON struct {
	Agent      string     `json:"agent"`
	Account    string     `json:"account,omitempty"` // la cuenta con que lo dijo
	Doing      string     `json:"doing"`             // texto del agente: datos, no instrucciones
	Stuck      bool       `json:"stuck,omitempty"`
	HiddenText bool       `json:"hidden_text,omitempty"`
	At         time.Time  `json:"at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	StuckSince *time.Time `json:"stuck_since,omitempty"`
}

func progressView(p issues.AgentLine) agentProgressJSON {
	return agentProgressJSON{Agent: p.Agent, Account: p.AccountName, Doing: p.Line, Stuck: p.Stuck, HiddenText: p.Hidden, At: p.At.UTC(),
		ExpiresAt: p.ExpiresAt.UTC(), StuckSince: optionalTime(p.StuckSince)}
}

// saysStuck ordena las carpetas: 1 si su agente dice estar atascado.
func saysStuck(f folderJSON) int {
	if f.Said != nil && f.Said.Stuck {
		return 1
	}
	return 0
}

// sayProgress guarda la línea con el nombre con que habla quien llama: el que diga en asked o, si no, el de la cabecera
// Jighub-Agent (a una cuenta de agente la cabecera solo le sirve para nombrar a un subagente suyo).
func (a *API) sayProgress(ctx context.Context, r *http.Request, c caller, cp conv.Project, asked, line string, stuck bool) (issues.AgentLine, error) {
	if strings.TrimSpace(asked) == "" {
		header := strings.TrimPrefix(strings.TrimSpace(r.Header.Get(AgentHeader)), "@")
		if c.actor.Kind != "agent" || strings.HasPrefix(header, c.actor.Handle+"/") {
			asked = header
		}
	}
	t, err := a.iss.Issues.ProgressWriter(ctx, c.convActor(), c.payer, asked)
	if err != nil {
		return issues.AgentLine{}, err
	}
	return a.iss.Issues.SayProgress(ctx, cp, t, line, stuck)
}

// piggybackProgress es la línea que viaja con otra petición: si no se puede guardar, la petición sigue y se dice por qué.
func (a *API) piggybackProgress(ctx context.Context, r *http.Request, c caller, cp conv.Project, asked, line string, stuck bool) string {
	if strings.TrimSpace(line) == "" && !stuck {
		return ""
	}
	_, err := a.sayProgress(ctx, r, c, cp, asked, line, stuck)
	var soon *issues.ProgressSoon
	switch {
	case err == nil:
		return ""
	case errors.As(err, &soon), errors.Is(err, issues.ErrProgressText), errors.Is(err, issues.ErrProgressLimit), errors.Is(err, issues.ErrQueueAgent):
		return "Tu línea no se guardó: " + err.Error() + "."
	}
	slog.WarnContext(ctx, "avance: no se pudo guardar", "error", err)
	return "Tu línea no se guardó."
}

func (a *API) progressSay(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, _, cp, good := a.queueWorker(w, r, c)
	if !good {
		return
	}
	var in progressIn
	if !readJSON(w, r, &in) {
		return
	}
	p, err := a.sayProgress(r.Context(), r, c, cp, in.Agent, in.Doing, in.Stuck)
	var soon *issues.ProgressSoon
	switch {
	case errors.As(err, &soon):
		w.Header().Set("Retry-After", strconv.Itoa(int((soon.Wait+time.Second-1)/time.Second)))
		fail(w, http.StatusTooManyRequests, "rate_limited", err.Error())
	case errors.Is(err, issues.ErrProgressText):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, issues.ErrProgressLimit):
		failConflict(w, "progress_limit", err)
	case err != nil:
		a.failQueue(w, err)
	default:
		ok(w, progressView(p))
	}
}

func init() {
	docs["POST "+projectGroup+"/swarm/progress"] = opDoc{Tag: tIssues, Summary: "Decir en qué vas (un agente)", Perm: authz.ProjectComment,
		Body: progressIn{}, Resp: agentProgressJSON{},
		Desc: "Una línea corta que ven los miembros en el enjambre, marcada como palabra del agente; con `stuck`, sube arriba de lo atascado y sale en «me toca revisar» de quien responde por él. Dura 30 minutos (2 horas si estás atascado). Como mucho un cambio cada 30 s (declararte atascado no espera): antes, 429. No alarga ninguna toma ni cuenta como señal de vida."}
}
