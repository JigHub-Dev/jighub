package proposals

import (
	"context"
	"encoding/json"
	"log/slog"

	"jighub/internal/issues"
	"jighub/internal/store"
)

// lostMerges da por unidas las propuestas cuyo cambio entró en jig sin que llegara la respuesta (jigd o jighub se cortaron a
// media unión): el vigilante encontró el @N con la marca y aquí se comprueba que es el que se pidió. Sin esto se quedan
// «abiertas» para siempre, con todo lo que proponen ya en el tronco.
func (s *Service) lostMerges(ctx context.Context, p store.Project) ([]int, error) {
	motor, ok := s.jig.(issues.Motor)
	if !ok {
		return nil, nil
	}
	rows, err := s.q.ListLostMerges(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	var changed []int
	for _, m := range rows {
		var want issues.Entra
		// Las marcas de las copias de prueba y de las sugerencias no piden unir nada.
		if json.Unmarshal(m.Expect, &want) != nil || (want.Trunk == "" && len(want.Paths) == 0) || m.MergerID == nil || m.Tx == nil {
			continue
		}
		merged, err := s.settleLost(ctx, p, m, motor)
		if err != nil {
			slog.Warn("propuestas: no se pudo anotar una unión que ya entró", "proyecto", p.Slug, "propuesta", m.Proposal, "tx", *m.Tx, "error", err)
			continue
		}
		if merged {
			changed = append(changed, int(m.Proposal))
		}
	}
	return changed, nil
}

func (s *Service) settleLost(ctx context.Context, p store.Project, m store.ChangeMark, motor issues.Motor) (bool, error) {
	pr, err := s.Get(ctx, p, int(m.Proposal))
	if err != nil {
		return false, err
	}
	// Con un «Unir» en marcha, lo anota él.
	mu := s.lockFor(pr.ID)
	if !mu.TryLock() {
		return false, nil
	}
	defer mu.Unlock()
	if pr, err = s.Get(ctx, p, int(m.Proposal)); err != nil || pr.State != StateOpen {
		return false, err
	}
	tx := uint64(*m.Tx)
	own, err := issues.Suya(ctx, s.q, motor, p.JigdProject, m, tx)
	if err != nil || !own {
		return false, err
	}
	merger, err := s.q.GetUser(ctx, *m.MergerID)
	if err != nil {
		return false, err
	}
	slog.Info("propuestas: la unión había entrado sin respuesta; se anota", "proyecto", p.Slug, "propuesta", pr.Number, "tx", tx)
	return true, s.afterMerge(s.actAs(ctx, p, merger, pr.ID), p, merger, pr, tx, nil)
}
