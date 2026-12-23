package api

// La lista de «antes de publicar» de una versión y el cierre de su hito al publicarla:
//
//	GET  …/releases/{tag}/readiness
//	POST …/releases/{tag}/publish?close_milestone=true

import (
	"context"
	"log/slog"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/releases"
	"jighub/internal/store"
)

func init() {
	docs["GET "+projectGroup+"/releases/{tag}/readiness"] = opDoc{Tag: tVers, Summary: "Qué mirar antes de publicar", Perm: authz.ProjectLand, Resp: releases.Readiness{},
		Desc: "De un borrador: si su `@N` está en verde, si hay un incidente abierto en su tronco, si lleva cambios revertidos después, qué queda abierto en su hito (el que se llama como la etiqueta, con o sin la «v») y si no tiene notas. De una publicada, solo si su hito sigue abierto. `state` es `ok`, `warn` o `info`. Solo avisa: nada impide publicar."}
}

func (a *API) relMilestones() releases.MilestoneSource {
	if a.iss.Issues == nil {
		return nil
	}
	return a.iss.Issues
}

// relReadyLine pregunta por el tronco del que sale la versión; de una publicada de principal no hace falta.
func (a *API) relReadyLine(ctx context.Context, p store.Project, rel releases.Release) releases.ReadyLine {
	if !rel.Draft && rel.OnPrincipal() {
		return releases.ReadyLine{}
	}
	if rel.OnPrincipal() {
		if ps, err := a.rel.Principal(ctx, p); err == nil {
			return releases.ReadyLine{Known: true, Green: ps.Green, GreenFull: ps.GreenFull, Incident: ps.Incident, Reverts: ps.Reverts}
		}
		return releases.ReadyLine{}
	}
	all, err := a.rel.Trunks.Infos(ctx, p)
	if t, ok := all[releases.TrunkName(rel.Trunk)]; err == nil && ok {
		line := releases.LineOfTrunk(t)
		if !rel.Draft {
			if line.Newer, err = a.rel.Rels.HasNewerOnTrunk(ctx, p, rel); err != nil {
				slog.WarnContext(ctx, "api: sin saber si salió otra versión del mismo tronco", "proyecto", p.Slug, "error", err)
				return releases.ReadyLine{}
			}
		}
		return line
	}
	return releases.ReadyLine{}
}

func (a *API) relReadiness(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "release", r.PathValue("tag")) {
		return
	}
	rel, good := a.relOf(w, r, c, p)
	if !good {
		return
	}
	ctx := r.Context()
	out, err := releases.BeforePublishing(ctx, a.relMilestones(), cp, rel, a.relReadyLine(ctx, p, rel))
	if err != nil {
		slog.ErrorContext(ctx, "api: antes de publicar", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el hito de la versión.")
		return
	}
	ok(w, out)
}

// closeMilestoneOnPublish cierra el hito de la versión recién publicada si se pidió. La versión ya salió: un fallo aquí se dice
// en la respuesta y no la deshace.
func (a *API) closeMilestoneOnPublish(r *http.Request, c caller, p store.Project, cp conv.Project, rel releases.Release, j *releaseJSON) {
	if r.URL.Query().Get("close_milestone") != "true" || a.iss.Issues == nil {
		return
	}
	ctx := r.Context()
	list, err := a.iss.Issues.Milestones(ctx, cp)
	m, found := releases.MilestoneFor(list, rel.Tag)
	if err == nil && found {
		err = a.iss.Issues.SetMilestoneOpen(ctx, cp, c.convActor(), m.ID, false)
	}
	switch {
	case err != nil:
		slog.ErrorContext(ctx, "api: cerrar el hito al publicar", "error", err)
		j.MilestoneError = "La versión se publicó, pero el hito no se cerró."
	case !found:
		j.MilestoneError = "No hay un hito que se llame como la etiqueta: no se cerró ninguno."
	default:
		a.auditProject(r, c, p, audit.MilestoneChanged, "milestone", m.ID.String())
		j.MilestoneClosed = m.Title
	}
}
