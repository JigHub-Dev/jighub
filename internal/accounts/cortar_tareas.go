package accounts

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/store"
)

// Los motivos que quedan en una tarea parada porque dejó de estar activa la cuenta que la lanzó. Se guardan con la ejecución y
// se traducen al pintarla (textos, lista «ejecucion»).
const (
	StoppedAgent       = "El agente se desactivó."                    // idioma: no, se guarda con la ejecución
	StoppedResponsible = "Se desactivó quien responde por el agente." // idioma: no, se guarda con la ejecución
	StoppedPerson      = "La cuenta se desactivó."                    // idioma: no, se guarda con la ejecución
	StoppedDeleted     = "La cuenta se borró."                        // idioma: no, se guarda con la ejecución
)

// StoppedRunDetails son esos motivos: al terminar, una tarea cancelada los conserva y una que ya había acabado los suelta.
func StoppedRunDetails() []string {
	return []string{StoppedAgent, StoppedResponsible, StoppedPerson, StoppedDeleted}
}

// stopsFor es lo que queda en las tareas al desactivar una cuenta de ese tipo: en las suyas y en las de sus agentes.
func stopsFor(kind string) (own, agents string) {
	if kind == "agent" {
		return StoppedAgent, ""
	}
	return StoppedPerson, StoppedResponsible
}

// stopTasks pide cancelar, en la transacción del corte, lo que esas cuentas tienen lanzado y sin terminar. Es la misma marca
// que deja «Cancelar»: después se corta en jig (OnRunsStopped) o lo hace el reloj de tareas. Reactivar no la quita.
func stopTasks(ctx context.Context, q *store.Queries, c Cut, ids []uuid.UUID) ([]uuid.UUID, error) {
	if c.Stop == "" {
		return nil, nil
	}
	agents := c.StopAgents
	if agents == "" {
		agents = c.Stop
	}
	rows, err := q.CortarTareas(ctx, store.CortarTareasParams{UserID: c.User, Detail: c.Stop, DetailAgents: agents, Ids: ids})
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, r := range rows {
		org := r.OrgID
		if err := audit.Write(ctx, q, audit.Event{OrgID: &org, ActorKind: "system", Action: audit.TaskRunCanceled, ResourceKind: "task_run",
			ResourceID: r.ID.String(), Detail: map[string]any{"project": r.Slug, "task": r.Task, "tx": r.Tx, "motivo": c.Reason}}); err != nil {
			return nil, err
		}
		out = append(out, r.ID)
	}
	return out, nil
}

// stopRuns corta ya las tareas paradas. Se llama después de la transacción.
func (s *Service) stopRuns(ctx context.Context, ids []uuid.UUID) {
	if s.OnRunsStopped != nil && len(ids) > 0 {
		s.OnRunsStopped(context.WithoutCancel(ctx), ids)
	}
}
