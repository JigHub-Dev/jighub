package conv

import (
	"context"

	"jighub/internal/store"
)

// LabelSwap es LabelChange para una etiqueta de grupo exclusivo (labels.Group): change pone la nueva y quita las otras de su
// grupo, todo en la misma transacción. added son las filas que puso; removed, los datos de cada etiqueta que quitó. Deja una
// entrada «unlabeled» por cada quitada y después la «labeled», y cuenta una sola escritura en el cupo de actor.
func (s *Service) LabelSwap(ctx context.Context, sub Subject, actor Actor, data map[string]any,
	change func(ctx context.Context, q *store.Queries) (added int64, removed []map[string]any, err error)) (bool, error) {
	if err := s.subjectOK(sub); err != nil {
		return false, err
	}
	var happened []Occurrence
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		happened = nil
		added, removed, err := change(ctx, q)
		if err != nil || added == 0 && len(removed) == 0 {
			return err
		}
		if err := s.ChargeIn(ctx, q, actor, sub.Project.ID, WriteLabel, 0); err != nil {
			return err
		}
		record := func(kind string, data map[string]any) error {
			happened = append(happened, Occurrence{Subject: sub, Actor: actor, Kind: kind, Data: data})
			undone, err := undoLabel(ctx, q, sub, actor, kind, data)
			if err != nil || undone {
				return err
			}
			return s.event(ctx, q, sub, actor, kind, data)
		}
		for _, d := range removed {
			if err := record("unlabeled", d); err != nil {
				return err
			}
		}
		if added > 0 {
			return record("labeled", data)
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
