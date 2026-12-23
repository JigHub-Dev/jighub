package deployments

// Qué @N admite un entorno además de «solo verificados»: lo que ya está en el entorno anterior, o una versión publicada. La
// vuelta atrás no lo exige.

import (
	"context"
	"fmt"
	"slices"
	"time"

	"jighub/internal/store"
)

// soak dice por qué tx todavía no lleva bastante en el entorno anterior a env: el motivo y, si se sabe, desde cuándo podrá.
// Vacío si no hay que esperar. Cuenta desde que ese @N (o uno posterior) está allí sin que una vuelta atrás lo haya quitado.
func (s *Service) soak(ctx context.Context, p store.Project, env Environment, tx uint64, now time.Time) (string, time.Time, error) {
	if env.PreviousMinutes <= 0 {
		return "", time.Time{}, nil
	}
	envs, err := s.q.ListEnvironments(ctx, p.ID)
	if err != nil {
		return "", time.Time{}, err
	}
	prev, ok := previousOf(envs, env)
	if !ok { // el primero no tiene de dónde subir
		return "", time.Time{}, nil
	}
	since, err := s.q.PresentSince(ctx, store.PresentSinceParams{ProjectID: p.ID, EnvironmentID: prev.ID, Tx: int64(tx)})
	if err != nil {
		return "", time.Time{}, err
	}
	if !since.Valid {
		return fmt.Sprintf("@%d ya no está en %s", tx, prev.Name), time.Time{}, nil
	}
	ready := since.Time.Add(time.Duration(env.PreviousMinutes) * time.Minute)
	if !ready.After(now) {
		return "", time.Time{}, nil
	}
	return fmt.Sprintf("@%d tiene que llevar %d minutos en %s, hasta el %s", tx, env.PreviousMinutes, prev.Name, utc(ready)), ready, nil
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
				return atField(invalid("%s solo admite versiones publicadas, y la de @%d está retirada: desplegarla lo decide una persona.", env.Name, tx), badTx)
			}
		}
		if !ok {
			return atField(invalid("%s solo admite versiones publicadas y @%d no lo es.", env.Name, tx), badTx)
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
		return atField(invalid("%s solo admite lo que ya está en %s, y allí todavía no hay nada.", env.Name, prev.Name), badTx)
	case uint64(cur.Tx) < tx:
		return atField(invalid("%s solo admite lo que ya está en %s: allí está @%d.", env.Name, prev.Name, cur.Tx), badTx)
	}
	return nil
}
