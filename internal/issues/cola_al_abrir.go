package issues

// Issues que nacen en la cola de agentes: se abren y se encolan en la misma transacción (lo usa el trabajo que se repite solo).

import (
	"context"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// QueueSpec es cómo entra en la cola un issue que nace en ella.
type QueueSpec struct {
	Priority int // -1, 0 o 1 (ParsePriority)
	Needs    []string
	// A quién le toca, ya leído: carpetas (ParseFolders), talla y nivel (0: sin decir).
	Folders     []string
	Size, Level int
}

// queueRoom toma el cierre de la cola del proyecto y comprueba que caben n más. Va lo primero de la transacción: quien lo
// tiene no espera después a nadie que tenga el número o los cupos de texto.
func queueRoom(ctx context.Context, q *store.Queries, p conv.Project, n int) error {
	if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
		return err
	}
	have, err := q.QueueCount(ctx, p.ID)
	if err != nil {
		return err
	}
	limits, err := queueLimits(ctx, q, p.ID)
	if err != nil {
		return err
	}
	if have+int64(n) > int64(limits.Max) {
		return ErrQueueFull
	}
	return nil
}

// CheckPlan comprueba un plan sin crear nada: forma, títulos y textos. Para el que se guarda y se crea más tarde.
func CheckPlan(ctx context.Context, in PlanInput) error {
	items, err := planShape(in)
	if err != nil {
		return err
	}
	for k := range items {
		if k == 0 && in.Under > 0 { // el padre ya existe
			continue
		}
		if _, err := cleanTitle(items[k].in.Title); err != nil {
			return items[k].wrap(err)
		}
		if _, err := conv.ReadOpening(ctx, items[k].in.Body); err != nil {
			return items[k].wrap(err)
		}
	}
	return nil
}
