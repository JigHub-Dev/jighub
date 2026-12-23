package web

// La lista de «antes de publicar» en la ficha de una versión (releases/antes_de_publicar.go) y la casilla que cierra su hito
// al publicarla.

import (
	"context"
	"net/http"

	"jighub/internal/releases"
	"jighub/internal/store"
)

// relReadiness es la lista de rel para quien puede publicar. Si algo falla se enseña la ficha sin ella.
func (s *Server) relReadiness(r *http.Request, ref ProjectRef, st *Status, rel releases.Release) releases.Readiness {
	var hitos releases.MilestoneSource
	if s.issues != nil {
		hitos = s.issues
	}
	list, err := releases.BeforePublishing(r.Context(), hitos, convProject(ref), rel, s.relReadyLine(r.Context(), ref, st, rel))
	if err != nil {
		s.logErr(r, err)
	}
	return list
}

// relReadyLine pregunta por el tronco del que sale un borrador; de una publicada no hace falta.
func (s *Server) relReadyLine(ctx context.Context, ref ProjectRef, st *Status, rel releases.Release) releases.ReadyLine {
	if !rel.Draft || st == nil {
		return releases.ReadyLine{}
	}
	if rel.OnPrincipal() {
		ps := s.principalState(ctx, ref, *st)
		return releases.ReadyLine{Known: true, Green: ps.Green, GreenFull: ps.GreenFull, Incident: ps.Incident, Reverts: ps.Reverts}
	}
	all, err := s.trunks.Infos(ctx, ref.Project)
	if t, ok := all[releases.TrunkName(rel.Trunk)]; err == nil && ok {
		return releases.LineOfTrunk(t)
	}
	return releases.ReadyLine{}
}

// closeMilestoneOnPublish cierra el hito de la versión recién publicada si se marcó la casilla.
func (s *Server) closeMilestoneOnPublish(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, rel releases.Release) {
	if r.FormValue("cerrar_hito") != "1" || s.issues == nil {
		return
	}
	if _, err := s.closeReleaseMilestone(r.Context(), ref, u, rel.Tag); err != nil {
		s.logErr(r, err)
		s.avisoSet(w, "aviso", "La versión se publicó, pero el hito no se cerró. Ciérralo desde Hitos.")
	}
}

// closeReleaseMilestone cierra el hito que se llama como tag y da su título; vacío si no hay ninguno.
func (s *Server) closeReleaseMilestone(ctx context.Context, ref ProjectRef, u store.User, tag string) (string, error) {
	if s.issues == nil {
		return "", nil
	}
	list, err := s.issues.Milestones(ctx, convProject(ref))
	if err != nil {
		return "", err
	}
	m, ok := releases.MilestoneFor(list, tag)
	if !ok {
		return "", nil
	}
	return m.Title, s.issues.SetMilestoneOpen(ctx, convProject(ref), convActor(u), m.ID, false)
}
