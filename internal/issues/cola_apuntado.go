package issues

// Lo que deja apuntado un plan (docs/diseno/COLA-DE-AGENTES.md): un agente no llena la cola, pero sabe qué carpetas toca cada
// tarea y qué pide. Se guarda al crear el plan y se usa la primera vez que la tarea entra en la cola, donde quien la pone no
// diga otra cosa. Solo estrecha a quién le toca: la prioridad y el meterla siguen siendo de una persona.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

func keepQueueHint(ctx context.Context, q *store.Queries, project, issue uuid.UUID, needs, folders []string, size, level int) error {
	if len(needs) == 0 && len(folders) == 0 && size == 0 && level == 0 {
		return nil
	}
	return q.QueueHintPut(ctx, store.QueueHintPutParams{IssueID: issue, ProjectID: project, Needs: needs, Folders: folders,
		Size: int16(size), Level: int16(level)})
}

// takeQueueHint gasta lo apuntado y rellena lo que quien encola no dijo: vacío o sin decir, en un issue que aún no estaba.
func takeQueueHint(ctx context.Context, q *store.Queries, project, issue uuid.UUID, needs, folders *[]string, size, level **int16) error {
	h, err := q.QueueHintTake(ctx, store.QueueHintTakeParams{IssueID: issue, ProjectID: project})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(*needs) == 0 {
		*needs = h.Needs
	}
	if len(*folders) == 0 {
		*folders = h.Folders
	}
	if *size == nil || **size == 0 {
		*size = &h.Size
	}
	if *level == nil || **level == 0 {
		*level = &h.Level
	}
	return nil
}
