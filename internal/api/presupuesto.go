package api

// Presupuesto de tokens (docs/diseno/PRESUPUESTO-DE-TOKENS.md). Aquí solo se lee: cuánto queda y si hay freno. Ponerlo,
// quitarlo y levantar el freno es de una persona en la web, así que ningún token puede.

import (
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/presupuesto"
)

type tokenBudgetJSON struct {
	Scope string `json:"scope"`           // project o agent
	Agent string `json:"agent,omitempty"` // con scope agent
	// Period es day, week o month; period_start y period_end son el de ahora, en UTC (el final no entra).
	Period      string `json:"period"`
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	Limit       int64  `json:"limit"`
	Used        int64  `json:"used"`
	Remaining   int64  `json:"remaining"`
	WarnPercent int    `json:"warn_percent"`
	Stopped     bool   `json:"stopped"`
	Reason      string `json:"reason,omitempty"`
	// AppliesToYou: este presupuesto frena a la cuenta que pregunta (solo a agentes).
	AppliesToYou bool `json:"applies_to_you"`
}

type tokenBudgetsJSON struct {
	// Stopped dice que a quien pregunta lo frena alguno; Reason, cuál y quién lo levanta.
	Stopped bool   `json:"stopped"`
	Reason  string `json:"reason,omitempty"`
	// Remaining es lo menos que le queda entre los que le alcanzan; falta si ninguno le alcanza.
	Remaining *int64            `json:"remaining,omitempty"`
	Data      []tokenBudgetJSON `json:"data"`
}

// SetBudgets conecta el servicio de presupuestos.
func (a *API) SetBudgets(s *presupuesto.Service) { a.budgets = s }

func (a *API) registerTokenBudget() {
	a.handle("GET /api/v1/projects/{org}/{project}/token-budget", a.need(a.tokenBudgetView))
}

func (a *API) tokenBudgetView(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	out := tokenBudgetsJSON{Data: []tokenBudgetJSON{}}
	if a.budgets == nil {
		ok(w, out)
		return
	}
	states, err := a.budgets.List(r.Context(), p)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el presupuesto.")
		return
	}
	// Los presupuestos nombran agentes, su gasto y su tope: son de los miembros. A quien no lo es solo le llega el freno que le
	// alcanza, con la misma frase con la que se le rechaza.
	member := a.member(r.Context(), c, p)
	for _, s := range states {
		b := tokenBudgetJSON{Scope: "project", Period: s.Period, PeriodStart: s.Start.Format(time.DateOnly), PeriodEnd: s.End.Format(time.DateOnly),
			Limit: s.Tokens, Used: s.Used, Remaining: s.Remaining(), WarnPercent: s.WarnPercent, Stopped: s.Stopped(), Reason: s.Reason,
			AppliesToYou: s.Applies(c.actor)}
		if s.Agent != nil {
			b.Scope, b.Agent = "agent", s.Handle
		}
		if b.AppliesToYou {
			if b.Stopped && !out.Stopped {
				out.Stopped, out.Reason = true, b.Reason
			}
			if member && (out.Remaining == nil || b.Remaining < *out.Remaining) {
				left := b.Remaining
				out.Remaining = &left
			}
		}
		if member {
			out.Data = append(out.Data, b)
		}
	}
	ok(w, out)
}

func init() {
	docs["GET /api/v1/projects/{org}/{project}/token-budget"] = opDoc{Tag: tTokenUsage, Summary: "Presupuesto de tokens y lo que queda", Perm: authz.ProjectRead, Resp: tokenBudgetsJSON{},
		Desc: "Los presupuestos del proyecto y de sus agentes con lo gastado en el periodo de ahora. `remaining` y `stopped` de arriba son los de quien pregunta. `data` y `remaining` son de los miembros del proyecto: a quien no lo es solo le llega `stopped` y `reason` si un freno le alcanza. Con un freno, tomar de la cola, proponer y entrar responden 403 (`budget_exhausted` o `cannot_land_now`). El gasto lo declara quien gasta: es un freno cooperativo. Se pone y se levanta solo en la web."}
}
