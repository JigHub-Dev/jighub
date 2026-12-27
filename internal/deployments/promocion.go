package deployments

// Qué @N admite un entorno además de «solo verificados»: lo que ya está en el entorno anterior, o una versión publicada. La
// vuelta atrás no lo exige.

import (
	"context"
	"slices"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// soak dice por qué tx todavía no lleva bastante en el entorno anterior a env: el motivo y, si se sabe, desde cuándo podrá.
// Vacío si no hay que esperar. Cuenta desde que ese @N (o uno posterior) está allí sin que una vuelta atrás lo haya quitado.
func (s *Service) soak(ctx context.Context, p store.Project, env Environment, tx uint64, now time.Time) (string, time.Time, error) {
	why, ready, err := s.soakFrase(ctx, p, env, tx, now)
	if why == nil {
		return "", ready, err
	}
	return why.ES(), ready, err
}

// soakFrase es soak con el motivo en los dos idiomas; nil si no hay que esperar.
func (s *Service) soakFrase(ctx context.Context, p store.Project, env Environment, tx uint64, now time.Time) (textos.EntregaAFrase, time.Time, error) {
	if env.PreviousMinutes <= 0 {
		return nil, time.Time{}, nil
	}
	envs, err := s.q.ListEnvironments(ctx, p.ID)
	if err != nil {
		return nil, time.Time{}, err
	}
	prev, ok := previousOf(envs, env)
	if !ok { // el primero no tiene de dónde subir
		return nil, time.Time{}, nil
	}
	since, err := s.q.PresentSince(ctx, store.PresentSinceParams{ProjectID: p.ID, EnvironmentID: prev.ID, Tx: int64(tx)})
	if err != nil {
		return nil, time.Time{}, err
	}
	if !since.Valid {
		return func(ctx context.Context) string { return textos.EntregaFYaNoEsta.T(ctx, tx, prev.Name) }, time.Time{}, nil
	}
	ready := since.Time.Add(time.Duration(env.PreviousMinutes) * time.Minute)
	if !ready.After(now) {
		return nil, time.Time{}, nil
	}
	return func(ctx context.Context) string {
		return textos.EntregaFTieneQueLlevar.T(ctx, tx, env.PreviousMinutes, prev.Name) + textos.EntregaFHastaEl.T(ctx, idioma.DiaHora(ctx, ready.UTC())+" UTC")
	}, ready, nil
}

// previousOf es el entorno anterior en el orden; falso si env es el primero.
func previousOf(envs []store.Environment, env Environment) (store.Environment, bool) {
	i := slices.IndexFunc(envs, func(e store.Environment) bool { return e.ID == env.ID })
	if i <= 0 {
		return store.Environment{}, false
	}
	return envs[i-1], true
}

// checkPromotion dice por qué tx no puede entrar en env; nil si puede.
func (s *Service) checkPromotion(ctx context.Context, p store.Project, env Environment, who Who, tx uint64) error {
	if env.ReleasedOnly {
		// A una versión retirada solo la despliega una persona.
		ok, err := s.q.HasPublishedReleaseAt(ctx, store.HasPublishedReleaseAtParams{ProjectID: p.ID, Tx: int64(tx), OfferedOnly: !who.Actor.IsHuman()})
		if err != nil {
			return err
		}
		if !ok && !who.Actor.IsHuman() {
			if any, err := s.q.HasPublishedReleaseAt(ctx, store.HasPublishedReleaseAtParams{ProjectID: p.ID, Tx: int64(tx)}); err != nil {
				return err
			} else if any {
				return atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaFSoloPublicadasRetirada.T(ctx, env.Name, tx) }), badTx)
			}
		}
		if !ok {
			return atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaFSoloPublicadas.T(ctx, env.Name, tx) }), badTx)
		}
	}
	if !env.RequiresPrevious {
		return nil
	}
	envs, err := s.q.ListEnvironments(ctx, p.ID)
	if err != nil {
		return err
	}
	prev, ok := previousOf(envs, env)
	if !ok { // el primero no tiene de dónde subir
		return nil
	}
	current, err := s.current(ctx, p)
	if err != nil {
		return err
	}
	switch cur, ok := current[prev.ID]; {
	case !ok:
		return atField(invalidEntregaA(func(ctx context.Context) string { return textos.EntregaFSoloAnteriorNada.T(ctx, env.Name, prev.Name) }), badTx)
	case uint64(cur.Tx) < tx:
		return atField(invalidEntregaA(func(ctx context.Context) string {
			return textos.EntregaFSoloAnterior.T(ctx, env.Name, prev.Name) + textos.EntregaFAlliEsta.T(ctx, int64(cur.Tx))
		}), badTx)
	}
	return nil
}
