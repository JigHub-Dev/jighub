package proposals

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// «Exigir conversaciones resueltas» (la regla de protección de ramas de GitHub): con ella, una propuesta con hilos por línea
// sin resolver no se une, ni a mano ni por la API ni con «Unir cuando pase». Un comentario pendiente de enviar no cuenta.

// RequiresResolved dice si rige en el proyecto: la pide él o su organización.
func (s *Service) RequiresResolved(ctx context.Context, p store.Project) (bool, error) {
	own, err := s.ProjectRequiresResolved(ctx, p)
	if err != nil || own || s.pool == nil {
		return own, err
	}
	floor, err := accounts.ReviewFloorOf(ctx, db.Joined{Pool: s.pool}, p.OrgID)
	return floor.RequireResolved, err
}

// ProjectRequiresResolved dice si la pide el proyecto, sin mirar la organización. Es lo que se edita.
func (s *Service) ProjectRequiresResolved(ctx context.Context, p store.Project) (bool, error) {
	r, err := s.q.GetProposalSettings(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return r.RequireResolved, err
}

// SetRequireResolved la enciende o la apaga. El permiso lo comprueba quien llama.
func (s *Service) SetRequireResolved(ctx context.Context, p store.Project, on bool) error {
	return s.q.SetProposalRequireResolved(ctx, store.SetProposalRequireResolvedParams{ProjectID: p.ID, RequireResolved: on})
}

// unresolved es cuántos hilos por línea de la propuesta siguen sin resolver.
func (s *Service) unresolved(ctx context.Context, p store.Project, number int) (int, error) {
	n, err := s.q.PageCounts(ctx, store.PageCountsParams{ProjectID: p.ID, SubjectKind: "proposal", SubjectKey: strconv.Itoa(number)})
	return int(n.OpenLines), err
}

// unresolvedText va en español (la API, MCP y jh); unresolvedSaid, en el idioma de ctx.
func unresolvedText(n int) string { return unresolvedSaid(idioma.Con(context.Background(), "es"), n) }

func unresolvedSaid(ctx context.Context, n int) string {
	return textos.RevisionCompararPropConversacionesSinResolver.T(ctx, n)
}

// openThreads dice si el proyecto exige resolverlas y, si lo exige, cuántas quedan.
func (s *Service) openThreads(ctx context.Context, p store.Project, number int) (need bool, n int, err error) {
	if need, err = s.RequiresResolved(ctx, p); err != nil || !need {
		return need, 0, err
	}
	n, err = s.unresolved(ctx, p, number)
	return need, n, err
}

// resolvedGuard es el motivo por el que no se puede unir, como error de quien lo pide; nil si nada lo impide.
func (s *Service) resolvedGuard(ctx context.Context, p store.Project, number int) error {
	_, n, err := s.openThreads(ctx, p, number)
	if err != nil || n == 0 {
		return err // ante la duda, no se une
	}
	return decir(func(c context.Context) string {
		return textos.RevisionCompararPropResolverAntes.T(c, unresolvedSaid(c, n))
	})
}
