package api

// GET …/contributors: quién ayuda en un proyecto y con quién responde por cada agente. Las reglas de quién sale son de
// community.Contributors.

import (
	"log/slog"
	"net/http"
	"time"

	"jighub/internal/community"
)

type contributorsJSON struct {
	Days int        `json:"days"` // 0: desde siempre
	From *time.Time `json:"from,omitempty"`
	community.Contributors
}

func (a *API) registerContributors() {
	a.handle("GET "+projectGroup+"/contributors", a.any(a.contributors))
}

func (a *API) contributors(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	days := community.ContributorDays(r.URL.Query().Get("days"))
	from, to := community.ContributorWindow(days, time.Now())
	found, err := com.Contributors(r.Context(), c.actor, p, from, to)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: quién contribuye", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer quién contribuye.")
		return
	}
	out := contributorsJSON{Days: days, Contributors: found}
	if !from.IsZero() {
		utc := from.UTC()
		out.From = &utc
	}
	ok(w, out)
}
