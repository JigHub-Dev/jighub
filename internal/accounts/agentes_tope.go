package accounts

// Los dos topes de agentes de una persona.
//
// Activos: el de la instalación (`AgentsPerPerson`) o el que la administración le puso por encima (`agent_grants`). Un agente
// desactivado o borrado no cuenta; por eso reactivar vuelve a comprobarlo.
//
// Altas por día (`AgentsPerDay`): las de las últimas 24 horas, propias y de organizaciones. Cada alta deja para siempre una
// cuenta, su nombre ocupado y su auditoría, así que desactivar o quitar el agente no devuelve la plaza.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/store"
)

// MaxAgentLimit es el tope más alto que se puede poner: más es un error al escribir.
const MaxAgentLimit = 10_000

// agentRoom falla si a person no le cabe otro agente activo además de los que tiene sin contar except. Deja un cerrojo
// hasta el fin de la transacción de q. La administración está exenta.
func (s *Service) agentRoom(ctx context.Context, q *store.Queries, c Caller, person, except uuid.UUID) error {
	if s.AgentsPerPerson <= 0 || c.Actor.Admin {
		return nil
	}
	if err := q.LockAgentsOfPerson(ctx, person); err != nil {
		return err
	}
	limit, err := s.agentCap(ctx, q, person)
	if err != nil {
		return err
	}
	n, err := q.CountActiveAgentsOfPerson(ctx, store.CountActiveAgentsOfPersonParams{UserID: person, OtherThan: except})
	if err != nil {
		return err
	}
	if int(n) >= limit {
		return conflict("Llegaste al máximo de %d agentes activos por persona. No es cuestión de esperar: desactiva uno que no uses, o pide a la administración de esta instalación que te suba el tope.", limit)
	}
	return nil
}

// agentCap es el tope de agentes activos de person: el de la instalación o el que le puso la administración por encima.
func (s *Service) agentCap(ctx context.Context, q store.Querier, person uuid.UUID) (int, error) {
	grant, err := q.GetAgentGrant(ctx, person)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	return max(s.AgentsPerPerson, int(grant)), nil
}

// agentDaily falla si quien actúa ya creó AgentsPerDay agentes en las últimas 24 horas. Deja el mismo cerrojo que agentRoom
// hasta el fin de la transacción de q: dos altas a la vez no se saltan el tope. La administración está exenta.
func (s *Service) agentDaily(ctx context.Context, q *store.Queries, c Caller) error {
	if s.AgentsPerDay <= 0 || c.Actor.Admin {
		return nil
	}
	if err := q.LockAgentsOfPerson(ctx, c.Actor.ID); err != nil {
		return err
	}
	now := s.now()
	times, err := q.ListAgentCreationTimes(ctx, store.ListAgentCreationTimesParams{Person: c.Actor.ID,
		Since: pgtype.Timestamptz{Time: now.Add(-dailyWindow), Valid: true}})
	if err != nil || len(times) < s.AgentsPerDay {
		return err
	}
	// Vuelve a caber cuando salgan de la ventana las que sobran.
	retry := times[len(times)-s.AgentsPerDay].Time.Add(dailyWindow)
	in, at := waitFor(retry, now)
	return &Error{Kind: KindRate, Retry: retry.Sub(now), Msg: fmt.Sprintf("Llegaste al máximo de %d altas de agentes en 24 horas (cuentan los propios y los de organizaciones). "+
		"Desactivar o quitar un agente no devuelve el cupo. Puedes volver a intentarlo dentro de %s (a las %s UTC). "+
		"Es el mismo para todas las cuentas; solo lo puede subir la administración de esta instalación.", s.AgentsPerDay, in, at)}
}

// AdminAgentLimit devuelve la persona, cuántos agentes activos tiene y el tope que se le puso (0: ninguno).
func (s *Service) AdminAgentLimit(ctx context.Context, c Caller, handle string) (u store.User, active, grant int, err error) {
	if err = s.mustAdminWithToken(ctx, c, "cuentas"); err != nil {
		return u, 0, 0, err
	}
	if u, err = s.userByHandle(ctx, handle); err != nil {
		return u, 0, 0, err
	}
	if u.Kind != "person" {
		return u, 0, 0, notFound("El tope de agentes es de las personas.")
	}
	n, err := s.q.CountActiveAgentsOfPerson(ctx, store.CountActiveAgentsOfPersonParams{UserID: u.ID})
	if err != nil {
		return u, 0, 0, err
	}
	g, err := s.q.GetAgentGrant(ctx, u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return u, int(n), int(g), err
}

// CheckAgentLimit dice si a una persona con ese tope puesto (0: ninguno) se le puede poner n (0: volver al de la
// instalación, base).
func CheckAgentLimit(base, grant, n int) error {
	switch {
	case base <= 0:
		return invalid("Esta instalación no tiene tope de agentes: no hay nada que subir.")
	case n == 0 && grant == 0:
		return conflict("Ya tiene el tope de la instalación.")
	case n != 0 && n <= base:
		return invalid("El tope nuevo tiene que ser mayor que el de la instalación (%d).", base)
	case n > MaxAgentLimit:
		return invalid("Ese tope es demasiado grande.")
	}
	return nil
}

// AdminSetAgentLimit pone el tope de una persona (n 0: vuelve al de la instalación) y lo deja en la auditoría.
func (s *Service) AdminSetAgentLimit(ctx context.Context, c Caller, handle string, n int) (store.User, error) {
	u, _, grant, err := s.AdminAgentLimit(ctx, c, handle)
	if err != nil {
		return u, err
	}
	if err := CheckAgentLimit(s.AgentsPerPerson, grant, n); err != nil {
		return u, err
	}
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		action := audit.AgentLimitSet
		if n == 0 {
			action = audit.AgentLimitCleared
			if err := q.DeleteAgentGrant(ctx, u.ID); err != nil {
				return err
			}
		} else {
			by := c.Actor.ID
			if err := q.SaveAgentGrant(ctx, store.SaveAgentGrantParams{UserID: u.ID, MaxAgents: int32(n), SetBy: &by}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{Action: action, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: map[string]any{"antes": grant, "ahora": n, "instalacion": s.AgentsPerPerson}}.By(c.Actor))
	})
	return u, err
}
