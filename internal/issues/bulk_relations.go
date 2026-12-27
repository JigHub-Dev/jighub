package issues

import (
	"context"
	"strconv"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// ErrBulkNumber es el valor de una acción en lote de relaciones que no es un número de issue.
var ErrBulkNumber = idioma.NuevoError(textos.IssuesENumero)

// bulkRelation aplica «padre» (do = parent) o «bloqueado por» (do = blocked_by) al issue `n` con las mismas reglas de siempre:
// sin ciclos, hasta MaxDepth niveles y el destino del mismo proyecto (SetParent y AddBlocker las comprueban). changed es falso
// si el issue ya estaba así: ese padre ya era el suyo, o ese bloqueador ya lo bloqueaba.
func (s *Service) bulkRelation(ctx context.Context, p conv.Project, n int, actor conv.Actor, do, value string) (changed bool, err error) {
	target, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(value), "#"))
	if err != nil || target <= 0 {
		return false, ErrBulkNumber
	}
	rel, err := s.Relations(ctx, p, n)
	if err != nil {
		return false, err
	}
	if do == "parent" {
		if rel.Parent != nil && rel.Parent.Number == target {
			return false, nil
		}
		return true, s.SetParent(ctx, p, n, actor, target)
	}
	for _, b := range rel.BlockedBy {
		if b.Number == target {
			return false, nil
		}
	}
	return true, s.AddBlocker(ctx, p, n, actor, target)
}
