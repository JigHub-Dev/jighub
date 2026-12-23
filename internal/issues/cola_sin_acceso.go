package issues

// La cola no cuenta como freno a quien ya no tiene acceso: el asignado que no puede leer el proyecto (salió del equipo, se
// traspasó, o quien responde por el agente lo perdió) ni la pregunta «bloqueado» de una cuenta que ya no puede trabajar aquí.
// La asignación no se quita: eso lo decide una persona, y quien gestiona los issues ve quién es (QueueItem.NoAccess).

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
)

// Las cuentas que hoy frenan algo de la cola: asignadas a un issue abierto de ella o a un sub-issue abierto suyo, y (asked)
// las que dejaron en él una pregunta «bloqueado» sin contestar. Mismas filas que miran QueueNext y QueueList.
const queueAccountsSQL = `
SELECT a.user_id, false AS asked
FROM issue_queue q JOIN issues i ON i.id = q.issue_id JOIN issue_assignees a ON a.issue_id = i.id
WHERE q.project_id = $1 AND i.state = 'open' AND a.user_id IS NOT NULL
UNION
SELECT a.user_id, false
FROM issue_queue q JOIN issue_parents ip ON ip.parent_id = q.issue_id JOIN issues c ON c.id = ip.child_id AND c.state = 'open'
    JOIN issue_assignees a ON a.issue_id = c.id
WHERE q.project_id = $1 AND a.user_id IS NOT NULL
UNION
SELECT aq.asker, true
FROM issue_queue q JOIN agent_questions aq ON aq.issue_id = q.issue_id
WHERE q.project_id = $1 AND aq.state = 'waiting' AND aq.blocked AND aq.asker IS NOT NULL`

// queueGone son las cuentas que la cola deja de contar.
type queueGone struct {
	assigned []uuid.UUID // asignadas que no pueden leer el proyecto
	asked    []uuid.UUID // con una pregunta «bloqueado» que no pueden trabajar en él
}

func (s *Service) queueGone(ctx context.Context, p conv.Project) (queueGone, error) {
	out := queueGone{assigned: []uuid.UUID{}, asked: []uuid.UUID{}}
	if s.QueueAccess == nil {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, queueAccountsSQL, p.ID)
	if err != nil {
		return out, err
	}
	type held struct {
		user  uuid.UUID
		asked bool
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (held, error) {
		var h held
		err := row.Scan(&h.user, &h.asked)
		return h, err
	})
	if err != nil {
		return out, err
	}
	type access struct{ reads, works bool }
	seen := map[uuid.UUID]access{}
	for _, h := range list {
		a, known := seen[h.user]
		if !known {
			a.reads, a.works = s.QueueAccess(ctx, h.user, p.ID)
			seen[h.user] = a
		}
		switch {
		case h.asked && !a.works:
			out.asked = append(out.asked, h.user)
		case !h.asked && !a.reads:
			out.assigned = append(out.assigned, h.user)
		}
	}
	return out, nil
}

// splitNames parte la lista «a, b» de QueueList (un nombre no lleva comas); nil si está vacía.
func splitNames(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ", ")
}
