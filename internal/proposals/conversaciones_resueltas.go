package proposals

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// «Exigir conversaciones resueltas» (la regla de protección de ramas de GitHub): con ella, una propuesta con hilos por línea
// sin resolver no se une, ni a mano ni por la API ni con «Unir cuando pase». Un comentario pendiente de enviar no cuenta.

// RequiresResolved dice si el proyecto la exige.
func (s *Service) RequiresResolved(ctx context.Context, p store.Project) (bool, error) {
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

func unresolvedText(n int) string {
	if n == 1 {
		return "Queda 1 conversación sin resolver."
	}
	return fmt.Sprintf("Quedan %d conversaciones sin resolver.", n)
}

// resolvedGuard es el motivo por el que no se puede unir, como error de quien lo pide; nil si nada lo impide.
func (s *Service) resolvedGuard(ctx context.Context, p store.Project, number int) error {
	need, err := s.RequiresResolved(ctx, p)
	if err != nil || !need {
		return err
	}
	n, err := s.unresolved(ctx, p, number)
	if err != nil || n == 0 {
		return err // ante la duda, no se une
	}
	return fail("%s Este proyecto pide resolverlas antes de unir. No se unió.", unresolvedText(n))
}
