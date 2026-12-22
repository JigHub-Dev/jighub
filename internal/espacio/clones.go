package espacio

// Lo que hace falta para los clones de git que jighub deja en su disco (espejos e importaciones): no se sabe cuánto ocuparán, así
// que se les aparta lo que pueden llegar a crecer y se les corta ahí.

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
)

// Free es lo que le queda libre al dueño de la organización (o a la instalación, si es menos); limited false: sin tope.
func (s *Service) Free(ctx context.Context, org uuid.UUID) (free int64, limited bool, err error) {
	if !s.Enforced() {
		return 0, false, nil
	}
	o, err := s.OwnerOf(ctx, org)
	if err != nil {
		return 0, false, err
	}
	st, err := s.Balance(ctx, o, 0, nil)
	if err != nil || st.Limit == nil && st.global == nil {
		return 0, false, err
	}
	free = noCeiling
	if st.Limit != nil {
		free = max(*st.Limit-st.Used(), 0)
	}
	if st.global != nil {
		free = min(free, st.room())
	}
	return free, true, nil
}

// Rebalance vuelve a repartir los topes en jig del dueño de la organización, tras soltar lo apartado. Si falla, lo hace la
// vuelta siguiente de Sweep.
func (s *Service) Rebalance(ctx context.Context, org uuid.UUID) {
	if !s.Enforced() {
		return
	}
	o, err := s.OwnerOf(ctx, org)
	if err == nil {
		_, err = s.Balance(ctx, o, 0, nil)
	}
	if err != nil {
		slog.WarnContext(ctx, "espacio: los topes se repartirán en la vuelta siguiente", "error", err)
	}
}
