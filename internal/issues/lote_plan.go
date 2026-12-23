package issues

// En lote sobre un plan (docs/ISSUES.md): en vez de dar los números, «lo que cuelga de #N», a todos los niveles y solo de este
// proyecto. Sirve para cerrar, mover de hito o meter en la cola un plan entero sin copiar su lista. Aquí solo se eligen los
// issues: el cambio y sus permisos son los del lote de siempre.

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"jighub/internal/conv"
)

// ErrPlanBulk es un plan al que no se le puede aplicar esa acción en lote.
var ErrPlanBulk = errors.New("no se puede aplicar al plan")

// PlanTargets elige a qué sub-issues de #under toca la acción: cerrar, asignar y demás van a lo abierto; reabrir, a lo
// cerrado; etiquetar e hito, a todo; la cola, a lo abierto sin sub-issues abiertos (lo que es trabajo); sacar de la cola, a
// todo y al propio #under. unchanged son los que ya están en la cola y, al encolar sin decir prioridad, conservan la suya.
func (s *Service) PlanTargets(ctx context.Context, p conv.Project, under int, action, value string) (numbers, unchanged []int, err error) {
	bad := func(format string, a ...any) ([]int, []int, error) {
		return nil, nil, fmt.Errorf("%w: "+format, append([]any{ErrPlanBulk}, a...)...)
	}
	if action == "parent" || action == "transfer" {
		return bad("poner padre o mover un plan entero lo desharía: di los números")
	}
	tree, err := s.Tree(ctx, p, under)
	if err != nil {
		return nil, nil, err
	}
	if tree.More {
		return bad("#%d tiene más de %d sub-issues: di los números", under, MaxTreeNodes)
	}
	for _, n := range tree.Flat() {
		if n.Project != "" {
			continue
		}
		open := n.State == "open"
		var take bool
		switch action {
		case "label", "unlabel", "milestone", "dequeue":
			take = true
		case "reopen":
			take = !open
		case "queue":
			take = open && !slices.ContainsFunc(n.Children, func(c *Node) bool { return c.State == "open" })
		default:
			take = open
		}
		if take {
			numbers = append(numbers, n.Number)
		}
	}
	if action == "dequeue" {
		numbers = append(numbers, under)
	}
	if action == "queue" && value == "" {
		items, err := s.Queue(ctx, p)
		if err != nil {
			return nil, nil, err
		}
		// El que cambió de texto o agotó sus intentos se deja pasar: el lote lo dirá como fallo.
		healthy := map[int]bool{}
		for _, it := range items {
			healthy[it.Number] = !it.Changed && !it.Exhausted()
		}
		numbers = slices.DeleteFunc(numbers, func(n int) bool {
			if healthy[n] {
				unchanged = append(unchanged, n)
			}
			return healthy[n]
		})
	}
	if len(numbers)+len(unchanged) == 0 {
		return bad("#%d no tiene sub-issues a los que aplicarlo", under)
	}
	slices.Sort(numbers)
	slices.Sort(unchanged)
	return numbers, unchanged, nil
}
