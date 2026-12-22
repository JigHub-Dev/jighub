package api

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"jighub/internal/auditstream"
	"jighub/internal/authz"
)

// auditStreamJSON es el estado de un destino del envío de la auditoría. No lleva claves ni la dirección entera.
type auditStreamJSON struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Kind          string     `json:"kind"`
	Format        string     `json:"format"`
	Host          string     `json:"host"`
	State         string     `json:"state"`
	Pending       int64      `json:"pending"`
	LagSeconds    int64      `json:"lag_seconds"`
	Sent          int64      `json:"sent"`
	Skipped       int64      `json:"skipped"`
	MaxPending    int        `json:"max_pending"`
	Dropped       int64      `json:"dropped"`
	DroppedFrom   *time.Time `json:"dropped_from,omitempty"`
	DroppedTo     *time.Time `json:"dropped_to,omitempty"`
	LastSentAt    *time.Time `json:"last_sent_at,omitempty"`
	LastEventAt   *time.Time `json:"last_event_at,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
	LastErrorAt   *time.Time `json:"last_error_at,omitempty"`
	PausedAt      *time.Time `json:"paused_at,omitempty"`
	PausedReason  string     `json:"paused_reason,omitempty"`
	NextAttemptAt *time.Time `json:"next_attempt_at,omitempty"`
}

func (a *API) auditStreamRoutes() {
	a.handle("GET /api/v1/orgs/{org}/audit-streams", a.need(a.auditStreams))
}

// auditStreams pide lo mismo que la web: una persona dueña de la organización. Un token limitado a proyectos no sirve,
// porque la auditoría es de toda la organización. Crear y cambiar destinos es de la web, con la identidad confirmada.
func (a *API) auditStreams(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	role, err := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar tu rol.")
		return
	}
	if !c.actor.IsHuman() || role != authz.RoleOwner || c.actor.Token != nil && len(c.actor.Token.ProjectIDs) > 0 {
		a.deny(w, r, c, authz.OrgAudit, "org", org.Slug)
		return
	}
	list, err := a.t.AuditStreams.List(r.Context(), auditstream.Scope{Org: org.ID})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los destinos.")
		return
	}
	now := time.Now()
	out := make([]auditStreamJSON, len(list))
	for i, s := range list {
		host := ""
		if u, err := url.Parse(s.URL); err == nil {
			host = u.Host
		}
		out[i] = auditStreamJSON{ID: s.ID.String(), Name: s.Name, Kind: s.Kind, Format: s.Format, Host: host, State: s.State(), Pending: s.Pending,
			LagSeconds: int64(s.Lag(now).Seconds()), Sent: s.Sent, Skipped: s.Skipped,
			MaxPending: auditstream.MaxQueued, Dropped: s.Dropped, DroppedFrom: s.DroppedFrom, DroppedTo: s.DroppedTo, LastSentAt: s.LastSentAt, LastEventAt: s.LastEventAt,
			LastError: s.LastError, LastErrorAt: s.LastErrorAt, PausedAt: s.PausedAt, PausedReason: s.PausedReason, NextAttemptAt: s.NextAttemptAt}
	}
	slices.SortFunc(out, func(x, y auditStreamJSON) int { return strings.Compare(x.ID, y.ID) })
	if pg, good := paginate(w, r, out, func(s auditStreamJSON) string { return s.ID }, ascKey); good {
		ok(w, pg)
	}
}
