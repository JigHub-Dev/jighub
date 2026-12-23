package proposals

import (
	"context"

	"jighub/internal/store"
)

// La red de derivados (COMUNIDAD §5): cuántos hay y cuáles están al día con su original.

// NetworkMax es de cuántos derivados se calcula la puesta al día en una petición; del resto no se dice nada.
const NetworkMax = 50

// OriginTip es la punta del tronco del original.
func (s *Service) OriginTip(ctx context.Context, origin store.Project) (uint64, error) {
	lr, err := s.jig.Log(ctx, origin.JigdProject, 0, 0, 1)
	return lr.Tip, err
}

// Behind dice cuántos cambios del original, con punta tip, le faltan a derived según lo ya anotado. No escribe nada y no autoriza:
// ctx debe ver las dos organizaciones. known es falso si no se sabe hasta dónde está al día.
func (s *Service) Behind(ctx context.Context, derived, origin store.Project, tip uint64) (n int, known bool, err error) {
	synced, err := s.SyncedNow(ctx, derived, origin)
	if err != nil {
		return 0, false, err
	}
	n, known = behindOrigin(synced, tip)
	return n, known, nil
}

func behindOrigin(synced, tip uint64) (int, bool) {
	switch {
	case synced == 0 || tip == 0:
		return 0, false
	case tip > synced:
		return int(tip - synced), true
	}
	return 0, true
}
