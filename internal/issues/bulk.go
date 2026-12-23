package issues

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/conv"
)

// BulkAction es una acción en lote sobre varios issues a la vez.
type BulkAction struct {
	Do    string // close | reopen | label | unlabel | assign | unassign | milestone | status | type | estimate | due_on | parent | blocked_by | queue | dequeue
	Value string // motivo (close: resolved|not_planned), etiqueta (id), persona, hito (id; vacío lo quita), columna, número del padre o del bloqueador (`7` o `#7`), prioridad en la cola
}

// BulkResult dice qué pasó con cada issue: los que cambiaron y los que se saltaron (ya estaban así) o fallaron.
type BulkResult struct {
	Done    []int
	Skipped []int // ya estaban así
	Failed  map[int]string
	// Errs es el error de cada fallo, para quien necesita distinguir la causa (ciclo, profundidad, no existe…).
	Errs map[int]error
	// Moved es, al mover a otro proyecto (bulk_mover.go), el número que cada uno tiene allí.
	Moved map[int]int
}

// Bulk aplica la acción a cada issue. Un fallo en uno no detiene a los demás. Quien llama ya comprobó los permisos.
func (s *Service) Bulk(ctx context.Context, p conv.Project, numbers []int, actor conv.Actor, a BulkAction) BulkResult {
	if a.Do == "queue" || a.Do == "dequeue" {
		return s.bulkQueue(ctx, p, numbers, actor, a) // bulk_cola.go
	}
	res := BulkResult{Failed: map[int]string{}, Errs: map[int]error{}}
	for _, n := range numbers {
		var err error
		switch a.Do {
		case "close":
			reason := a.Value
			if reason == "" {
				reason = Resolved
			}
			err = s.Close(ctx, p, n, actor, reason, 0)
		case "reopen":
			err = s.Reopen(ctx, p, n, actor)
		case "label", "unlabel":
			var id uuid.UUID
			if id, err = uuid.Parse(a.Value); err == nil {
				var changed bool
				if a.Do == "label" {
					changed, err = s.labels.Apply(ctx, Subject(p, n), id, actor)
				} else {
					changed, err = s.labels.Remove(ctx, Subject(p, n), id, actor)
				}
				if err == nil && !changed {
					res.Skipped = append(res.Skipped, n)
					continue
				}
			}
		case "assign":
			err = s.Assign(ctx, p, n, actor, a.Value)
		case "unassign":
			err = s.Unassign(ctx, p, n, actor, a.Value)
		case "milestone":
			if a.Value == "" {
				err = s.SetMilestone(ctx, p, n, actor, nil)
			} else {
				var id uuid.UUID
				if id, err = uuid.Parse(a.Value); err == nil {
					err = s.SetMilestone(ctx, p, n, actor, &id)
				}
			}
		case "status":
			err = s.SetStatus(ctx, p, n, actor, a.Value)
		case "type":
			err = s.SetType(ctx, p, n, actor, a.Value)
		case "estimate":
			err = s.SetEstimate(ctx, p, n, actor, a.Value)
		case "due_on":
			err = s.SetDue(ctx, p, n, actor, a.Value)
		case "parent", "blocked_by":
			var changed bool
			if changed, err = s.bulkRelation(ctx, p, n, actor, a.Do, a.Value); err == nil && !changed {
				res.Skipped = append(res.Skipped, n)
				continue
			}
		default:
			err = errors.New("acción desconocida: " + a.Do)
		}
		switch {
		case err == nil:
			res.Done = append(res.Done, n)
		case errors.Is(err, ErrState):
			res.Skipped = append(res.Skipped, n)
		default:
			res.Failed[n], res.Errs[n] = err.Error(), err
		}
	}
	return res
}

// ParseNumbers lee una lista de números (`12,15`, `#12 #15`) y descarta lo que no lo es.
func ParseNumbers(vals []string) []int {
	var out []int
	seen := map[int]bool{}
	for _, v := range vals {
		for _, f := range splitFields(v) {
			if n, err := strconv.Atoi(f); err == nil && n > 0 && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

func splitFields(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r >= '0' && r <= '9' {
			cur += string(r)
		} else if cur != "" {
			out = append(out, cur)
			cur = ""
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
