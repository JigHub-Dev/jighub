package api

// Lo de un agente que sigue en pie (`GET /api/v1/agents/{handle}/revertible`), por tandas para `POST …/reverts`. Lo arma
// internal/parte, lo mismo que la web; `jh agente revertibles` lee de aquí. Solo una persona: a un agente, 403. No escribe nada.

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/parte"
	"jighub/internal/revert"
)

const agentRevertibleRoute = "/api/v1/agents/{handle}/revertible"

type agentRevertibleJSON struct {
	Agent    string                       `json:"agent"`
	Since    time.Time                    `json:"since"`
	Until    time.Time                    `json:"until"`
	Projects []agentRevertibleProjectJSON `json:"projects"`
	Closed   int                          `json:"closed,omitempty"` // proyectos con algo en pie donde no puedes revertir
	Omitted  int                          `json:"omitted,omitempty"`
}

type agentRevertibleProjectJSON struct {
	Project string             `json:"project"`
	URL     string             `json:"url"`
	Changes []reportChangeJSON `json:"changes"` // del más nuevo al más viejo
	// Batches son las selecciones para `POST …/reverts`, en el orden en que se revierten.
	Batches   []string `json:"batches"`
	Older     int      `json:"older,omitempty"`     // en pie y sin listar
	Unscanned bool     `json:"unscanned,omitempty"` // entró más de lo que se mira de una vez
}

func (a *API) agentRevertible(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	per, err := parte.Parse(q.Get("since"), q.Get("hours"), time.Time{}, time.Now())
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	list, err := a.reportSources().Standing(r.Context(), c.actor, r.PathValue("handle"), per)
	switch {
	case errors.Is(err, parte.ErrPeopleOnly):
		fail(w, http.StatusForbidden, "people_only", err.Error())
		return
	case errors.Is(err, parte.ErrNoAgent):
		fail(w, http.StatusNotFound, "not_found", err.Error())
		return
	case err != nil:
		reportFailed(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	base := strings.TrimRight(a.d.BaseURL, "/")
	out := agentRevertibleJSON{Agent: list.Agent, Since: list.Period.Since, Until: list.Period.Until, Projects: []agentRevertibleProjectJSON{},
		Closed: list.Closed, Omitted: list.Omitted}
	for _, p := range list.Projects {
		url := base + p.Path
		j := agentRevertibleProjectJSON{Project: p.Name, URL: url, Changes: []reportChangeJSON{}, Batches: []string{}, Older: p.Older, Unscanned: p.Unscanned}
		for _, x := range p.Changes {
			j.Changes = append(j.Changes, reportChangeJSON{Change: x.Tx, Agent: x.Agent, Motive: x.Motive, At: x.At.UTC(),
				URL: url + "/cambio/" + strconv.FormatUint(x.Tx, 10)})
		}
		for _, part := range p.Batches() {
			j.Batches = append(j.Batches, revert.FormatSelection(part))
		}
		out.Projects = append(out.Projects, j)
	}
	ok(w, out)
}

func init() {
	docs["GET "+agentRevertibleRoute] = opDoc{Tag: tCuenta, Summary: "Lo que entró de un agente y sigue en pie, por tandas", Perm: authz.ProjectLand,
		Resp: agentRevertibleJSON{}, Query: []Param{
			{Name: "since", In: "query", Type: "string", Desc: "Desde una fecha pasada, RFC 3339 o `2026-12-22T20:00` en UTC. Sin ella ni `hours`, las últimas 24 horas."},
			{Name: "hours", In: "query", Type: "integer", Desc: "Las últimas N horas, de 1 a 720. No va con `since`."},
		},
		Desc: "Solo una persona (también con su token): a un agente, 403 `people_only`. Los cambios del agente que entraron en el periodo y nadie ha deshecho, en los proyectos donde hoy puedes revertir, con `batches`: las selecciones de hasta 20 para `POST …/reverts`, que se revierten en ese orden y ensayan antes con `dry_run`. Solo lee; solo el tronco principal. `closed` cuenta los proyectos donde queda algo y no puedes revertir."}
}
