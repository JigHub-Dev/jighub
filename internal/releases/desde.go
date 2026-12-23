package releases

import (
	"context"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Brings es lo que trae `to` desde `from`; sin `from`, desde la versión publicada anterior de su línea (nil si es la primera).
// Devuelve también la versión desde la que se contó.
func (s *Service) Brings(ctx context.Context, p store.Project, cp conv.Project, to Release, from *Release) (Summary, *Release, error) {
	l, err := s.lineOf(ctx, p, to.Trunk, to.Tx, to.Tx, false)
	if err != nil {
		return Summary{}, nil, err
	}
	asked := from != nil
	if !asked {
		if from, err = s.previous(ctx, p, l); err != nil {
			return Summary{}, nil, err
		}
	}
	sp, ok := spanFrom(l, from)
	if !ok {
		if asked {
			return Summary{}, nil, fail("«%s» (%s) no es anterior a «%s» (%s): no hay cambios que contar de una a otra.", from.Tag, from.Ref(), to.Tag, to.Ref())
		}
		from = nil
		sp, _ = spanFrom(l, nil)
	}
	var fromTx uint64
	if from != nil {
		fromTx = from.Tx
	}
	sum, err := s.summarize(ctx, p, cp, sp, fromTx, to.Tx)
	return sum, from, err
}
