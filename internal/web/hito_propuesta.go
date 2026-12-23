package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/issues"
	"jighub/internal/store"
)

// El hito de una propuesta (internal/issues/hito_propuesta.go). Los hitos son de la sección Issues: apagada, no salen.

// loadPropMilestone pone en la vista el hito de la propuesta y, para quien puede cambiarlo (CanAssign), los abiertos.
func (s *Server) loadPropMilestone(ctx context.Context, ref ProjectRef, vm *PropVM) (err error) {
	if ref.Project.IssuesOff {
		return nil
	}
	p := convProject(ref)
	if vm.Milestone, err = s.issues.ProposalMilestone(ctx, p, vm.P.Number); err != nil || !vm.CanAssign {
		return err
	}
	all, err := s.issues.Milestones(ctx, p)
	if err != nil {
		return err
	}
	for _, m := range all {
		if m.State == "open" || vm.Milestone != nil && m.ID == vm.Milestone.ID {
			vm.Milestones = append(vm.Milestones, m)
		}
	}
	return nil
}

// propMilestone pone o quita el hito, con el mismo permiso que en un issue (project.land).
func (s *Server) propMilestone(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if ref.Project.IssuesOff {
		s.notFound(w, r)
		return
	}
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	var id *uuid.UUID
	code := ""
	if v := strings.TrimSpace(r.FormValue("hito")); v != "" {
		parsed, err := uuid.Parse(v)
		if err != nil {
			s.done(w, r, ref, "issue-hito", "hito")
			return
		}
		id = &parsed
	}
	if err := s.issues.SetProposalMilestone(r.Context(), convProject(ref), pr.Number, convActor(u), id); err != nil {
		if code = issueFlash(err); code == "no-guardado" {
			s.logErr(r, err)
		}
	}
	s.done(w, r, ref, code, "hito")
}

func milestoneProposalCounts(m issues.MilestoneProposals) string {
	return plural(m.Open, "abierta", "abiertas") + ", " + plural(m.Merged, "unida", "unidas") + ", " + plural(m.Closed, "cerrada sin unir", "cerradas sin unir")
}

func milestoneProposalState(p issues.MilestoneProposal) string {
	switch {
	case p.State == "merged":
		return "unida"
	case p.State == "closed":
		return "cerrada sin unir"
	case p.Draft:
		return "borrador"
	}
	return "abierta"
}

// quoteTitle pone comillas a un título con espacios dentro de una búsqueda.
func quoteTitle(t string) string {
	if strings.ContainsAny(t, " \t") {
		return `"` + t + `"`
	}
	return t
}
