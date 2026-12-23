package api

// «¿Qué ha hecho mi agente?» (internal/bitacora). Quién lo lee y qué ve lo decide el paquete; lo ajeno contesta 404.
//
//	GET /api/v1/agents/{handle}/activity?from=&until=&days=&org=&project=&kind=
//	GET /api/v1/agents/{handle}/activity/summary

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"jighub/internal/bitacora"
)

func (a *API) registerAgentActivity() {
	a.handle("GET /api/v1/agents/{handle}/activity", a.need(a.agentActivity))
	a.handle("GET /api/v1/agents/{handle}/activity/summary", a.need(a.agentActivitySummary))
}

type agentActionJSON struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"` // cambio, propuesta, issue, discusion, comentario, ejecucion o auditoria
	Org     string    `json:"org,omitempty"`
	Project string    `json:"project,omitempty"` // org/proyecto
	Ref     string    `json:"ref,omitempty"`     // @12, #3
	Title   string    `json:"title,omitempty"`   // motivo, título o tarea; en la auditoría, la acción
	State   string    `json:"state,omitempty"`
	URL     string    `json:"url,omitempty"`
	key     string    // cursor
}

type agentCountJSON struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type agentActivitySummaryJSON struct {
	Agent    string           `json:"agent"`
	From     time.Time        `json:"from"`
	Until    time.Time        `json:"until"`
	Org      string           `json:"org,omitempty"` // la respuesta se ciñe a esta organización
	Total    int              `json:"total"`
	Kinds    []agentCountJSON `json:"kinds"`
	Projects []agentCountJSON `json:"projects"`
	Tokens   int64            `json:"tokens"` // los que envió esos días, en proyectos de los que eres miembro
}

// readActivity lee lo que pide la ruta. Con falso ya contestó.
func (a *API) readActivity(w http.ResponseWriter, r *http.Request, c caller) (bitacora.Report, bool) {
	var none bitacora.Report
	q := r.URL.Query()
	from, until, err := bitacora.Period(q.Get("from"), q.Get("until"), q.Get("days"), time.Now())
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", err.Error())
		return none, false
	}
	if a.d.Activity == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La actividad de los agentes no está disponible en este servidor.")
		return none, false
	}
	if !knownChoice(w, http.StatusBadRequest, "invalid_request", "kind", strings.TrimSpace(q.Get("kind")), bitacora.Kinds) {
		return none, false
	}
	rep, err := a.d.Activity.Read(r.Context(), c.actor, r.PathValue("handle"),
		bitacora.Filter{From: from, Until: until, Org: q.Get("org"), Project: q.Get("project"), Kind: q.Get("kind")})
	var bad bitacora.BadFilter
	switch {
	case errors.As(err, &bad):
		fail(w, http.StatusBadRequest, "invalid_request", bad.Error())
	case errors.Is(err, bitacora.ErrNotFound), errors.Is(err, bitacora.ErrNoProject):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case err != nil:
		slog.ErrorContext(r.Context(), "api: actividad de un agente", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la actividad del agente.")
	default:
		w.Header().Set("Cache-Control", "private, no-store")
		return rep, true
	}
	return none, false
}

func (a *API) agentActivity(w http.ResponseWriter, r *http.Request, c caller) {
	rep, good := a.readActivity(w, r, c)
	if !good {
		return
	}
	out := a.agentActions(rep.Entries)
	if page, good := paginate(w, r, out, func(x agentActionJSON) string { return x.key }, descKey); good {
		ok(w, page)
	}
}

func (a *API) agentActions(entries []bitacora.Entry) []agentActionJSON {
	out := make([]agentActionJSON, len(entries))
	for i, e := range entries {
		out[i] = agentActionJSON{At: e.At, Kind: e.Kind, Org: e.Org, Project: e.Project, Ref: e.Ref, Title: e.Title, State: e.State, key: e.Key()}
		if e.Path != "" {
			out[i].URL = a.webURL(e.Path)
		}
	}
	return out
}

func (a *API) agentActivitySummary(w http.ResponseWriter, r *http.Request, c caller) {
	rep, good := a.readActivity(w, r, c)
	if !good {
		return
	}
	counts := func(in []bitacora.Count) []agentCountJSON {
		out := make([]agentCountJSON, len(in))
		for i, x := range in {
			out[i] = agentCountJSON{Name: x.Name, Count: x.N}
		}
		return out
	}
	ok(w, agentActivitySummaryJSON{Agent: rep.Agent.Handle, From: rep.From.UTC(), Until: rep.Until.UTC(), Org: rep.Only, Total: rep.Summary.Total,
		Kinds: counts(rep.Summary.Kinds), Projects: counts(rep.Summary.Projects), Tokens: rep.Summary.Tokens})
}
