package conv

import (
	"context"

	"jighub/internal/store"
)

// LabelStep es una etiqueta puesta («labeled») o quitada («unlabeled»), con los datos de su entrada en la línea de tiempo.
type LabelStep struct {
	Kind string
	Data map[string]any
}

// LabelSteps es LabelChange para varias etiquetas a la vez: una de grupo exclusivo (labels.Group) que quita las otras de su
// grupo, o un pedido de poner y quitar varias. change las aplica todas en la misma transacción y devuelve cuántas escrituras
// cuentan en el cupo de actor y qué cambió, que deja una entrada por paso en ese orden.
func (s *Service) LabelSteps(ctx context.Context, sub Subject, actor Actor,
	change func(ctx context.Context, q *store.Queries) (writes int, steps []LabelStep, err error)) (bool, error) {
	if err := s.subjectOK(sub); err != nil {
		return false, err
	}
	var happened []Occurrence
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		happened = nil
		writes, steps, err := change(ctx, q)
		if err != nil {
			return err
		}
		for range writes {
			if err := s.ChargeIn(ctx, q, actor, sub.Project.ID, WriteLabel, 0); err != nil {
				return err
			}
		}
		for _, st := range steps {
			happened = append(happened, Occurrence{Subject: sub, Actor: actor, Kind: st.Kind, Data: st.Data})
			undone, err := undoLabel(ctx, q, sub, actor, st.Kind, st.Data)
			if err != nil {
				return err
			}
			if undone {
				continue
			}
			if err := s.event(ctx, q, sub, actor, st.Kind, st.Data); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	for _, o := range happened {
		s.occurred(ctx, o)
	}
	return len(happened) > 0, nil
}
