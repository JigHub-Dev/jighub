package releases

import (
	"context"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/textos"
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
			return Summary{}, nil, failEntregaA(func(ctx context.Context) string {
				return textos.EntregaBNoEsAnterior.T(ctx, textos.EntregaBVersionRef{Tag: from.Tag, Ref: from.Ref()}, textos.EntregaBVersionRef{Tag: to.Tag, Ref: to.Ref()})
			})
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
