package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/releases"
)

type relScheduleIn struct {
	PublishAt time.Time `json:"publish_at"`
	// CloseMilestone: al publicarse, cerrar además el hito que se llama como la etiqueta.
	CloseMilestone bool `json:"close_milestone,omitempty"`
}

// relSchedule deja un borrador para que se publique solo a una hora (releases/programar.go), con lo mismo que pide publicarlo.
func (a *API) relSchedule(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "release", r.PathValue("tag")) || !a.gateBlocked(w, r, c, p) {
		return
	}
	var in relScheduleIn
	if !decodeBody(w, r, &in) {
		return
	}
	if in.PublishAt.IsZero() {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Falta `publish_at`, la hora en que se publica.",
			campoerr.Dato{Field: "publish_at", Expected: "una fecha en RFC 3339"})
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	ctx := r.Context()
	who, err := a.trunkActor(ctx, c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	with := releases.ScheduledWith{By: c.actor.ID, CloseMilestone: in.CloseMilestone}
	if c.actor.Token != nil {
		// Al llegar la hora se vuelve a mirar el token; lo que no está entre los tokens no se podría comprobar.
		id := c.actor.Token.ID
		switch _, err := a.d.Q.GetToken(ctx, id); {
		case errors.Is(err, pgx.ErrNoRows):
			fail(w, http.StatusUnprocessableEntity, "invalid", "Con esta credencial no se programa una publicación: usa la web o un token personal o de agente.")
			return
		case err != nil:
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el token.")
			return
		}
		with.Token = &id
	}
	rel, err := a.rel.Rels.Schedule(ctx, p, who, r.PathValue("tag"), in.PublishAt, time.Now(), with)
	if err != nil {
		a.failRel(w, err)
		return
	}
	a.relAudit(ctx, c, p, "release.schedule", rel.Tag)
	ok(w, a.relDetail(ctx, a.base(org, p), p, rel))
}

// relUnschedule quita la hora de un borrador.
func (a *API) relUnschedule(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "release", r.PathValue("tag")) || !a.gateBlocked(w, r, c, p) {
		return
	}
	ctx := r.Context()
	who, err := a.trunkActor(ctx, c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	rel, err := a.rel.Rels.Unschedule(ctx, p, who, r.PathValue("tag"))
	if err != nil {
		a.failRel(w, err)
		return
	}
	a.relAudit(ctx, c, p, "release.unschedule", rel.Tag)
	ok(w, a.relDetail(ctx, a.base(org, p), p, rel))
}
