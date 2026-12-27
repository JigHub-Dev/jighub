package deployments

// Volver a poner algo anterior a lo que hay en un entorno retira cambios, así que lo decide una persona: con su sesión en la
// web, o dando el visto bueno al pedido de un agente o de un token. Se mira al pedirlo y otra vez al ejecutarlo.

import (
	"context"

	"jighub/internal/store"
	"jighub/internal/textos"
)

// withSession dice si quien actúa es una persona con su sesión: ni un agente ni un token.
func withSession(who Who) bool { return who.Actor.IsHuman() && who.Actor.Token == nil }

// floorOf es el @N puesto en el entorno: el último que acabó bien (apuntado aquí o por una tarea que declara el entorno) o uno
// más nuevo que se esté poniendo. 0: nada.
func floorOf(ctx context.Context, q store.Querier, p store.Project, env string) (uint64, error) {
	tx, err := q.EnvironmentFloor(ctx, store.EnvironmentFloorParams{ProjectID: p.ID, Environment: env})
	return uint64(tx), err
}

// covered dice si lo que una persona autorizó sustituye justo a lo que hay puesto ahora.
func covered(replaces *int64, floor uint64) bool {
	return replaces != nil && uint64(*replaces) == floor
}

// Retreat es lo que un despliegue pendiente retiraría del entorno.
type Retreat struct {
	CurrentTx uint64 // lo puesto
	Changes   []Change
	Total     int64
}

// Retreat devuelve lo que d retiraría; nil si no es anterior a lo puesto o ya no está pendiente.
func (s *Service) Retreat(ctx context.Context, p store.Project, d Deployment) (*Retreat, error) {
	if d.State != StateRequested && d.State != StateAuthorized {
		return nil, nil
	}
	floor, err := floorOf(ctx, s.q, p, d.Environment)
	if err != nil || d.Tx >= floor {
		return nil, err
	}
	changes, total, err := s.Changes(ctx, p, d.Tx, floor)
	if err != nil {
		return nil, err
	}
	return &Retreat{CurrentTx: floor, Changes: changes, Total: total}, nil
}

func staleRetreat(env string, tx, floor uint64) error {
	return conflictEntregaA(func(ctx context.Context) string { return textos.EntregaARetiraCambios.T(ctx, tx, env, floor) })
}

// seenRetreat es el fallo de quien aprueba sin haber visto lo que se retira.
func seenRetreat(env string, floor, tx uint64) error {
	return conflictEntregaA(func(ctx context.Context) string {
		return textos.EntregaAApruebaRetira.T(ctx, env, floor, tx) + textos.EntregaAApruebaSustit.T(ctx, floor)
	})
}

// conflictEntregaA e invalidEntregaA son conflict e invalid con la frase en los dos idiomas; Msg sigue en español.
func conflictEntregaA(f textos.EntregaAFrase) error {
	return textos.EntregaAConFrase(conflict("%s", f.ES()), f)
}

func invalidEntregaA(f textos.EntregaAFrase) error {
	return textos.EntregaAConFrase(invalid("%s", f.ES()), f)
}
