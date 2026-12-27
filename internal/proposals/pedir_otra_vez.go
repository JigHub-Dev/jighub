package proposals

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
	"jighub/internal/textos"
)

// Volver a pedir revisión: a quien pidió cambios, o perdió su visto bueno, antes de la versión de ahora. El veredicto no se
// toca: sigue contando como antes hasta que esa persona opine de nuevo.

// AskAgain dice si, con la propuesta en la versión rev, a quien dio v se le puede volver a pedir que la mire.
func (r ReviewState) AskAgain(v Verdict, rev int) bool {
	return v.Version < rev && (v.Verdict == VerdictChanges || v.Verdict == VerdictApprove && r.DismissOnPush)
}

// AskReviewAgain pide de nuevo la revisión a quienes AskAgain señala y todavía pueden revisar (can). asked son aquellos a los
// que les llega ahora el aviso: quien ya la tenía pendiente no se repite. Quién puede pedirlo lo decide quien llama.
func (s *Service) AskReviewAgain(ctx context.Context, p store.Project, pr Proposal, asker store.User, can func(store.User) bool) (asked []string, err error) {
	if pr.State != StateOpen {
		return nil, diTexto1(textos.RevisionUnionPedirNoAbierta, pr.Number)
	}
	st, err := s.ReviewState(ctx, p, pr)
	if err != nil {
		return nil, err
	}
	var refused error // una regla (el tope de peticiones) no quita las que sí caben
	for _, v := range st.Standing {
		if v.ReviewerID == asker.ID || !st.AskAgain(v, pr.Rev) {
			continue
		}
		u, err := s.q.GetUser(ctx, v.ReviewerID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return asked, err
		}
		if u.DisabledAt.Valid || !can(u) {
			continue
		}
		done, err := s.AskReview(ctx, p, pr, asker, u)
		var rule *Error
		switch {
		case errors.As(err, &rule):
			refused = err
		case err != nil:
			return asked, err
		case done:
			asked = append(asked, u.Handle)
		}
	}
	if len(asked) == 0 {
		return nil, refused
	}
	return asked, nil
}
