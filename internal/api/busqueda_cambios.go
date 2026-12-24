package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/mensaje"
	"jighub/internal/rls"
)

// GET /api/v1/search/changes: buscar en los motivos de los cambios de todos los proyectos que el token puede leer
// (internal/codesearch/changes.go, docs/diseno/BUSCAR-CAMBIOS.md). La misma que `/buscar/cambios` en la web.

type changeSearchJSON struct {
	Projects   []changeSearchProjectJSON `json:"projects"`
	Unsearched []codeSearchSkipJSON      `json:"unsearched"`
	Searched   int                       `json:"searched"` // proyectos en los que se buscó, en esta petición
	Matches    int                       `json:"matches"`  // cambios que van en la respuesta
	// Stopped es «time» si se acabó el plazo antes de llegar a todos.
	Stopped string `json:"stopped,omitempty"`
	// Next, si no está vacío, va en `after` para seguir con los proyectos que faltan.
	Next string `json:"next,omitempty"`
	// Hint avisa, cuando no sale nada, de un filtro que aquí no hay y qué filtros valen.
	Hint string `json:"hint,omitempty"`
}

type changeSearchProjectJSON struct {
	Org     string             `json:"org"`
	Project string             `json:"project"`
	Changes []changeSearchItem `json:"changes"`
	// Older: añadiendo `proyecto:org/nombre antes:@older` a la consulta se sigue hacia atrás.
	Older uint64 `json:"older,omitempty"`
}

type changeSearchItem struct {
	Tx        uint64     `json:"tx"`
	Kind      string     `json:"kind"`
	Reverts   *uint64    `json:"reverts,omitempty"`
	Agent     string     `json:"agent"`
	Motive    string     `json:"motive"`
	Task      string     `json:"task,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	URL       string     `json:"url"`
	// InNotes: alguna palabra buscada está en las notas largas y no en el motivo ni en la tarea.
	InNotes bool `json:"in_notes,omitempty"`
	declaredMarksJSON
	signedJSON // en lo unido desde una propuesta (firma.go)
}

func (a *API) registerChangeSearch() {
	a.handle("GET /api/v1/search/changes", a.need(a.changeSearch))
}

func (a *API) changeSearch(w http.ResponseWriter, r *http.Request, c caller) {
	if a.t.SearchDB == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La búsqueda no está disponible.")
		return
	}
	q := r.URL.Query()
	if strings.TrimSpace(q.Get("q")) == "" {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "Falta q, qué buscar.")
		return
	}
	res, err := codesearch.ChangesEverywhere(r.Context(), a.d.Authz, a.d.Q, a.t.SearchDB, c.actor, q.Get("q"), q.Get("after"))
	var query *codesearch.QueryError
	switch {
	case err == nil:
	case r.Context().Err() != nil:
		fail(w, http.StatusServiceUnavailable, "server_busy", "La petición tardó demasiado.")
		return
	case errors.As(err, &query):
		fail(w, http.StatusUnprocessableEntity, "invalid_query", strings.TrimSpace(query.Reason+" "+query.Hint))
		return
	case errors.Is(err, codesearch.ErrBusy):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiadas búsquedas a la vez. Vuelve a intentarlo en unos segundos.")
		return
	case errors.Is(err, codesearch.ErrQuota):
		failSearchTime(w, err)
		return
	default:
		slog.Error("API: no se pudo buscar en los cambios", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo buscar.")
		return
	}
	out := changeSearchJSON{Projects: []changeSearchProjectJSON{}, Unsearched: []codeSearchSkipJSON{}, Searched: res.Searched,
		Matches: res.Matches, Next: res.Next}
	if res.Stopped == codesearch.StopTime {
		out.Stopped = "time"
	}
	for _, h := range res.Hits {
		p := changeSearchProjectJSON{Org: h.Org, Project: h.Project.Slug, Changes: []changeSearchItem{}, Older: uint64(h.Older)}
		base := a.webURL("/" + h.Org + "/" + h.Project.Slug)
		var declared []uint64
		for _, ch := range h.Changes {
			if ch.Declared {
				declared = append(declared, uint64(ch.Tx))
			}
		}
		marks := a.declaredMarks(r.Context(), h.Project, declared)
		for _, ch := range h.Changes {
			item := changeSearchItem{Tx: uint64(ch.Tx), Kind: ch.Kind, Agent: ch.Agent, Motive: mensaje.Titulo(ch.Motive), Task: ch.Task,
				URL: base + "/cambio/" + strconv.FormatInt(ch.Tx, 10), InNotes: ch.InNotes, declaredMarksJSON: marks[uint64(ch.Tx)]}
			if ch.RevertOf != nil {
				v := uint64(*ch.RevertOf)
				item.Reverts = &v
			}
			if !ch.At.IsZero() {
				at := ch.At
				item.CreatedAt = &at
			}
			p.Changes = append(p.Changes, item)
		}
		signRows(rls.WithOrg(r.Context(), h.Project.OrgID), a, h.Project.ID, p.Changes, func(c *changeSearchItem) shown {
			return shown{c.Tx, &c.Agent, &c.Motive, &c.signedJSON}
		})
		out.Projects = append(out.Projects, p)
	}
	for _, x := range res.Unsearched {
		out.Unsearched = append(out.Unsearched, codeSearchSkipJSON{Org: x.Org, Project: x.Project.Slug, Reason: x.Why})
	}
	if out.Matches == 0 {
		out.Hint = codesearch.ForeignFilterHint(codesearch.HintChanges, q.Get("q"))
	}
	okDiff(w, out)
}
