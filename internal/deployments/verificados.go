package deployments

import (
	"context"
	"math"

	"jighub/internal/store"
	"jighub/internal/textos"
)

// Qué @N está verificado. El verde de jig es del tronco, no de cada cambio: todo @N hasta el último verde entró antes de una
// verificación que pasó, pero el estado en @N puede llevar un cambio roto que el verificador revirtió después. Con un tronco
// lineal eso se sabe sin probar nada: hay un cambio <= @N cuya reversión, hecha por el verificador, es posterior a @N.

// Broken devuelve el cambio más viejo que el estado en tx todavía incluye y que el verificador revirtió después, con el @N que
// lo revirtió; ceros si no hay ninguno.
func (s *Service) Broken(ctx context.Context, p store.Project, tx uint64) (change, revert uint64, err error) {
	reverts, err := s.q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: 1})
	if err != nil {
		return 0, 0, err
	}
	now, then := undone(reverts, math.MaxInt64), undone(reverts, tx)
	for of, by := range now {
		if of <= tx && by > tx && then[of] == 0 && (change == 0 || of < change) && s.ByVerifier != nil && s.ByVerifier(ctx, p, by) {
			change, revert = of, by
		}
	}
	return change, revert, nil
}

// checkVerified es la condición de un entorno que solo admite verificados.
func (s *Service) checkVerified(ctx context.Context, p store.Project, env string, tx uint64) error {
	var green uint64
	if s.Verified != nil {
		var err error
		if green, err = s.Verified(ctx, p); err != nil {
			return conflictB(textos.EntregaFNoSeSabeVerificado)
		}
	}
	if green == 0 {
		return atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaFVerificadosNinguno.T(ctx, env) }), badTx)
	}
	if tx > green {
		return atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaFVerificadosUltimo.T(ctx, env, green) }), badTx)
	}
	change, revert, err := s.Broken(ctx, p, tx)
	if err != nil {
		return err
	}
	if change != 0 {
		return atField(invalidEntregaA(func(ctx context.Context) string {
			return textos.EntregaFIncluyeRevertido.T(ctx, tx, change, revert) + textos.EntregaFDespliegaPosterior.T(ctx, revert)
		}), badTx)
	}
	return nil
}
