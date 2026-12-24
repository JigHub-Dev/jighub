package proposals

// Un proyecto que solo recibe su historia (`jig push`) no admite propuestas nuevas ni versiones: nunca podrían unirse. Las
// abiertas se leen, se comentan y se cierran. Aquí está la regla para todas las vías (web, API, MCP, `jh`); al desenlazarlo
// vuelve a admitirlas.

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// ErrReceiveOnly es el «no» a abrir, reabrir o cambiar una propuesta en un proyecto enlazado.
var ErrReceiveOnly error = &Error{Msg: authz.ReceiveOnlyProposalPhrase, Forbidden: true}

// TakesNew devuelve ErrReceiveOnly si p no admite propuestas nuevas ni versiones. p es el destino: proponer desde un derivado de un
// proyecto enlazado hacia otro que no lo está sigue valiendo.
func (s *Service) TakesNew(ctx context.Context, p store.Project) error {
	linked, ok := s.jig.(interface {
		ReceiveOnly(context.Context, string) bool
	})
	if ok && p.JigdUnlinkedName == nil && linked.ReceiveOnly(ctx, p.JigdProject) {
		return ErrReceiveOnly
	}
	return nil
}
