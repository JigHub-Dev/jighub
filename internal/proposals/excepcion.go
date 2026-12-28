package proposals

// La excepción a «lo aprueba otra persona» en una propuesta: la regla es approvals.BySuggestion; aquí va qué es «puso algo» y
// quién tiene permiso, que es lo mismo que mira la unión (weigh).

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// SuggesterException dice si actor, impedido solo por haber sugerido, puede dar el visto bueno a pr. Quien ya tiene en pr un
// visto bueno que hoy cuenta no puede dar otro; si caduca o lo retira, vuelve a contar como persona que puede. Y con uno de
// otra persona y ninguno por dar (o ninguno exigido), no la hay: no está solo ni hace falta.
func (s *Service) SuggesterException(ctx context.Context, p store.Project, actor authz.Actor, pr Proposal) (approvals.SuggesterException, error) {
	var given []store.ListLatestProposalVerdictsRow
	read := false
	counting := func(ctx context.Context) ([]store.ListLatestProposalVerdictsRow, error) {
		if read {
			return given, nil
		}
		var err error
		given, err = s.countingApprovals(ctx, p, pr)
		read = err == nil
		return given, err
	}
	rule := approvals.SuggesterRule{
		PutIn: func(ctx context.Context, r *approvals.Service, who authz.Actor) (bool, error) {
			return putIn(ctx, r, p, who, pr)
		},
		Can: func(ctx context.Context, u store.User) (bool, error) {
			why, err := s.mayApprove(ctx, p, u, authz.ActorOf(u))
			return why == (idioma.Texto{}), err
		},
		Done: func(ctx context.Context, u store.User) (bool, error) {
			rows, err := counting(ctx)
			return slices.ContainsFunc(rows, func(r store.ListLatestProposalVerdictsRow) bool { return r.ReviewerID == u.ID }), err
		},
		Covered: func(ctx context.Context, actor uuid.UUID) (bool, error) {
			set, err := s.ReviewSettings(ctx, p)
			if err != nil {
				return false, err
			}
			rows, err := counting(ctx)
			others := 0
			for _, r := range rows {
				if r.ReviewerID != actor {
					others++
				}
			}
			return others >= max(set.Need(), 1), err
		},
	}
	return (&approvals.Service{Q: s.q}).BySuggestion(ctx, p, actor, rule)
}

// putIn es ReviewRelation de una persona, mirado con la regla r.
func putIn(ctx context.Context, r *approvals.Service, p store.Project, who authz.Actor, pr Proposal) (bool, error) {
	if own, err := approvals.ActsForAuthor(ctx, r.Q, who.ID, pr.Author.ID); err != nil || own {
		return own, err
	}
	return r.OwnProposal(ctx, p, who, pr.Number)
}

// WhyNotYet explica a quien solo sugirió por qué todavía no puede; nil si no hay nada que explicar.
func (s *Service) WhyNotYet(ctx context.Context, p store.Project, actor authz.Actor, x approvals.SuggesterException) (func(context.Context) string, error) {
	sees := s.access != nil && s.access.Can(ctx, actor, authz.OrgRead, authz.OrgRes(p.OrgID))
	return (&approvals.Service{Q: s.q}).Why(ctx, p, x, sees)
}

// verdictBlocked dice si haber puesto algo le quita el valor al visto bueno de u. Uno dado por la excepción sigue valiendo
// mientras lo único que haya puesto sea lo que sugirió, aunque después llegue otra persona que habría podido darlo.
func (s *Service) verdictBlocked(ctx context.Context, p store.Project, u store.User, pr Proposal, bySuggestion bool) (bool, error) {
	_, related, err := s.ReviewRelation(ctx, p, u, pr)
	if err != nil || !related || !bySuggestion {
		return related, err
	}
	return putIn(ctx, (&approvals.Service{Q: s.q}).Forgiving(), p, authz.ActorOf(u), pr)
}

// countingApprovals son los vistos buenos de pr que hoy cuentan.
func (s *Service) countingApprovals(ctx context.Context, p store.Project, pr Proposal) ([]store.ListLatestProposalVerdictsRow, error) {
	set, err := s.ReviewSettings(ctx, p)
	if err != nil {
		return nil, err
	}
	rows, err := s.latestVerdicts(ctx, p, pr.ID)
	if err != nil {
		return nil, err
	}
	var out []store.ListLatestProposalVerdictsRow
	for _, r := range rows {
		if r.ClosedAt.Valid || r.Verdict != VerdictApprove {
			continue
		}
		counts, _, err := s.weigh(ctx, p, pr, set, r)
		if err != nil {
			return nil, err
		}
		if counts {
			out = append(out, r)
		}
	}
	return out, nil
}

// suggesterApprovals son, de los que cuentan, los dados por la excepción.
func (s *Service) suggesterApprovals(ctx context.Context, p store.Project, pr Proposal) ([]store.ListLatestProposalVerdictsRow, error) {
	rows, err := s.countingApprovals(ctx, p, pr)
	return slices.DeleteFunc(rows, func(r store.ListLatestProposalVerdictsRow) bool { return !r.BySuggestion }), err
}

// approvedBySuggestion dice si merger tiene en pr un visto bueno por la excepción que hoy cuenta.
func (s *Service) approvedBySuggestion(ctx context.Context, p store.Project, merger store.User, pr Proposal) (bool, error) {
	rows, err := s.suggesterApprovals(ctx, p, pr)
	return slices.ContainsFunc(rows, func(r store.ListLatestProposalVerdictsRow) bool { return r.ReviewerID == merger.ID }), err
}

// whoMergesReviewed dice quién une con revisión exigida; si alguien aprobó por la excepción, también lo nombra.
func (s *Service) whoMergesReviewed(ctx context.Context, p store.Project, pr Proposal) idioma.Texto {
	if rows, err := s.suggesterApprovals(ctx, p, pr); err == nil && len(rows) > 0 {
		return textos.RevisionUnionLaUneOtroOSugirio
	}
	return textos.RevisionUnionLaUneOtro
}
