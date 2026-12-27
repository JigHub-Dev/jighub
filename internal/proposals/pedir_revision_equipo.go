package proposals

import (
	"context"
	"errors"
	"slices"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Pedir revisión a un equipo («org/equipo») es pedírsela de una vez a cada una de sus personas, también las de sus
// subequipos, que pueda unir aquí; o, con one, a una sola de ellas (review.ByLoad). Con el reparto del equipo encendido, a
// las que diga (review.Split). No queda nada del equipo: cada quien tiene su petición, como si se le hubiera nombrado.

// AskTeamReview reparte la petición. found es false si el equipo no existe o quien pide no es de la organización. may dice
// si a esa cuenta se le puede pedir. No cuentan quien pide, quien propuso, quien responde por el agente que propuso ni
// quien puso algo en la propuesta. Con one, si alguien del equipo que puede ya la tiene pendiente no se pide a nadie más.
// asked son las personas a las que se pidió ahora; al llegar al máximo de peticiones se para.
func (s *Service) AskTeamReview(ctx context.Context, p store.Project, pr Proposal, asker store.User, orgSlug, teamSlug string, one bool, may func(store.User) bool) (asked int, found bool, err error) {
	return s.askTeamReview(ctx, p, pr, asker, orgSlug, teamSlug, one, 0, may)
}

// askTeamReview es AskTeamReview con un tope de peticiones nuevas (0: el del reparto, o ninguno).
func (s *Service) askTeamReview(ctx context.Context, p store.Project, pr Proposal, asker store.User, orgSlug, teamSlug string, one bool, limit int, may func(store.User) bool) (asked int, found bool, err error) {
	if pr.State != StateOpen {
		return 0, true, diTexto1(textos.RevisionUnionPedirNoAbierta, pr.Number)
	}
	people, err := review.TeamPeople(ctx, s.q, p.OrgID, asker, orgSlug+"/"+teamSlug)
	if errors.Is(err, review.ErrNoTeam) {
		return 0, false, nil
	} else if err != nil {
		return 0, false, err
	}
	var able []store.User
	for _, u := range people {
		if u.ID == asker.ID || !may(u) {
			continue
		}
		own, err := approvals.ActsForAuthor(ctx, s.q, u.ID, pr.Author.ID)
		if err == nil && !own {
			own, err = (&approvals.Service{Q: s.q}).OwnProposal(ctx, p, authz.ActorOf(u), pr.Number)
		}
		if err != nil {
			return 0, true, err
		}
		if !own {
			able = append(able, u)
		}
	}
	rule, err := review.TeamRule(ctx, s.q, p.OrgID, asker, orgSlug+"/"+teamSlug)
	if err != nil {
		return 0, true, err
	}
	want := 0 // todas
	if rule.On() || one {
		have, err := s.ReviewRequests(ctx, p, pr.Number)
		if err != nil {
			return 0, true, err
		}
		pending := func(u store.User) bool {
			return slices.ContainsFunc(have, func(r ReviewRequest) bool { return !r.Answered && r.UserID == u.ID })
		}
		if rule.On() {
			if able, want, err = review.Split(ctx, s.q, rule, able, pending, one); err != nil || want == 0 {
				return 0, true, err
			}
		} else {
			if slices.ContainsFunc(able, pending) {
				return 0, true, nil
			}
			if able, err = review.ByLoad(ctx, s.q, able); err != nil {
				return 0, true, err
			}
			want = 1
		}
	}
	if limit > 0 && (want == 0 || want > limit) {
		want = limit
	}
	for _, target := range able {
		done, err := s.AskReview(ctx, p, pr, asker, target)
		var full *Error
		if errors.As(err, &full) && asked > 0 {
			break
		} else if err != nil {
			return asked, true, err
		}
		if done {
			asked++
			if asked == want {
				break
			}
		}
	}
	return asked, true, nil
}
