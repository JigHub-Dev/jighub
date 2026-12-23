package api

// GET /api/v1/orgs/{org}/pulse: el resumen de un periodo de una organización, sumado entre los proyectos que quien llama
// puede leer (community.OrgPeriodSummary).

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
)

func (a *API) registerOrgPeriod() {
	a.handle("GET /api/v1/orgs/{org}/pulse", a.any(a.orgPeriodSummary))
}

func (a *API) orgPeriodSummary(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, _, good := a.orgTarget(w, r, com, c.actor, community.TieNone)
	if !good {
		return
	}
	q := r.URL.Query()
	asCSV, good := pulseAsCSV(w, q.Get("format"))
	if !good {
		return
	}
	from, to, err := community.PeriodWindow(q.Get("days"), q.Get("since"), q.Get("until"), time.Now())
	if errors.Is(err, community.ErrPeriod) {
		fail(w, http.StatusBadRequest, "invalid_request", "days va de 1 a 366; o since y until son fechas AAAA-MM-DD con como mucho 366 días entre ellas.")
		return
	}
	visible, err := a.d.Authz.VisibleProjects(r.Context(), c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	var mine []store.Project
	for _, p := range visible {
		if p.OrgID == org.ID {
			mine = append(mine, p)
		}
	}
	out, err := com.OrgPeriodSummary(r.Context(), org.Slug, mine, from, to)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: resumen de la organización", "organizacion", org.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo armar el resumen.")
		return
	}
	if asCSV {
		writeResponseCSV(w, r, org.Slug, out.Responses)
		return
	}
	ok(w, out)
}
