package proposals

import (
	"context"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Revisión exigida (reglas de organización, docs/diseno/reglas-de-organizacion.md): la propuesta la une una persona que no puso
// nada en ella. Lo demás que entraría a principal lo corta internal/jigd (revision.go).

// ReviewOwn es la negativa a quien intenta unir lo suyo en un proyecto que exige revisión.
const ReviewOwn = "Este proyecto exige revisión: una propuesta la une una persona que no puso nada en ella (no la escribió ni editó, ni lo hizo un agente suyo). No se unió: pídeselo a otra persona con permiso de escritura."

func (s *Service) reviewRequired(ctx context.Context, p store.Project) (bool, error) {
	held, err := s.q.ListJigProjectsRequiringReview(rls.Maintenance(ctx, "revisión exigida: alguna fila de ese proyecto de jig la pide"), []string{p.JigdProject})
	return len(held) > 0, err
}

// underReview devuelve la petición marcada para jig si merger puede unir pr. Sin la regla la deja como está.
func (s *Service) underReview(ctx context.Context, p store.Project, merger store.User, pr Proposal) (context.Context, error) {
	need, err := s.reviewRequired(ctx, p)
	if err != nil || !need {
		return ctx, err
	}
	if merger.Kind == "agent" {
		return ctx, fail("Este proyecto exige revisión: la propuesta la une una persona, no un agente. No se unió.")
	}
	own, err := approvals.ActsForAuthor(ctx, s.q, merger.ID, pr.Author.ID)
	if err == nil && !own {
		own, err = (&approvals.Service{Q: s.q}).OwnProposal(ctx, p, authz.ActorOf(merger), pr.Number)
	}
	if err != nil {
		return ctx, err // ante la duda, no se une
	}
	if own {
		return ctx, fail(ReviewOwn)
	}
	return jigd.Reviewed(ctx), nil
}
