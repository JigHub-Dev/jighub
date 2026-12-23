package issues

// Simulacro del lote (`dry_run`): lo que harían Bulk y TransferMany con las mismas comprobaciones, solo leyendo. No mira los
// topes de escritura, que solo se saben al escribir. Quien llama ya comprobó los permisos.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Plannable dice si PlanBulk sabe simular la acción. Padre, bloqueador y cola dependen de lo que hayan hecho los anteriores
// del mismo lote (ciclos, profundidad, orden): no se simulan.
func Plannable(do string) bool {
	switch do {
	case "close", "reopen", "label", "unlabel", "assign", "unassign", "milestone", "status", "type", "estimate", "due_on":
		return true
	}
	return false
}

// PlanBulk dice qué haría Bulk con cada issue, sin escribir nada. Done son los que cambiarían; Skipped, los que ya están así.
func (s *Service) PlanBulk(ctx context.Context, p conv.Project, numbers []int, a BulkAction) BulkResult {
	res := BulkResult{Failed: map[int]string{}, Errs: map[int]error{}}
	for _, n := range numbers {
		changes, err := s.planOne(ctx, p, n, a)
		switch {
		case errors.Is(err, ErrState) || err == nil && !changes:
			res.Skipped = append(res.Skipped, n)
		case err != nil:
			res.Failed[n], res.Errs[n] = err.Error(), err
		default:
			res.Done = append(res.Done, n)
		}
	}
	return res
}

// planOne hace las comprobaciones que Bulk hace antes de escribir y dice si el issue cambiaría.
func (s *Service) planOne(ctx context.Context, p conv.Project, n int, a BulkAction) (bool, error) {
	if a.Do == "reopen" {
		if err := s.notConverted(ctx, p, n); err != nil {
			return false, err
		}
	}
	i, err := s.Load(ctx, p, n)
	if err != nil {
		return false, err
	}
	assigned := func(name string) bool {
		return slices.ContainsFunc(i.Assignees, func(x Assignee) bool { return strings.EqualFold(x.Name, name) })
	}
	switch a.Do {
	case "close":
		return i.Open(), nil
	case "reopen":
		return !i.Open(), nil
	case "label", "unlabel":
		id, err := uuid.Parse(a.Value)
		if err != nil {
			return false, err
		}
		on := slices.ContainsFunc(i.Labels, func(l labels.Label) bool { return l.ID == id })
		return on == (a.Do == "unlabel"), nil
	case "assign":
		who, err := s.resolveAssignee(ctx, p, a.Value)
		if err != nil {
			return false, err
		}
		return !assigned(who.Name), nil
	case "unassign":
		return assigned(strings.TrimPrefix(strings.TrimSpace(a.Value), "@")), nil
	case "milestone":
		if a.Value == "" {
			return i.MilestoneID != nil, nil
		}
		id, err := uuid.Parse(a.Value)
		if err != nil {
			return false, err
		}
		if _, err := s.q.GetMilestone(ctx, store.GetMilestoneParams{ProjectID: p.ID, ID: id}); errors.Is(err, pgx.ErrNoRows) {
			return false, ErrMilestone
		} else if err != nil {
			return false, err
		}
		return i.MilestoneID == nil || *i.MilestoneID != id, nil
	case "status":
		if !has(Statuses, a.Value) {
			return false, ErrStatus
		}
		if !i.Open() {
			return false, ErrState
		}
		return i.Status != a.Value, nil
	case "type":
		to := ""
		if name := strings.TrimSpace(a.Value); name != "" {
			t, err := s.TypeByName(ctx, p.OrgID, name)
			if err != nil {
				return false, err
			}
			to = t.Name
		}
		return i.Type != to, nil
	case "estimate":
		scale, err := s.EstimateScale(ctx, p.ID)
		if err != nil {
			return false, err
		}
		v, err := ParseEstimate(scale, a.Value)
		if err != nil {
			return false, err
		}
		old, err := s.Get(ctx, p, n)
		if err != nil {
			return false, err
		}
		from, to := "", ""
		if old.Estimate != nil {
			from = EstimateLabel(scale, *old.Estimate)
		}
		if v != nil {
			to = EstimateLabel(scale, int(*v))
		}
		return from != to, nil
	case "due_on":
		v, err := ParseDue(a.Value)
		if err != nil {
			return false, err
		}
		return i.Due != dueText(v), nil
	}
	return false, errors.New("esa acción no se puede simular: " + a.Do)
}

// PlanTransferMany es TransferMany sin escribir: Done son los que se moverían, y el mapa dice de cada uno cuántos comentarios
// viajarían y qué etiquetas e hito se perderían.
func (s *Service) PlanTransferMany(ctx context.Context, from conv.Project, numbers []int, to conv.Project, actor conv.Actor) (BulkResult, map[int]TransferResult) {
	res := BulkResult{Failed: map[int]string{}, Errs: map[int]error{}}
	each := map[int]TransferResult{}
	sorted := slices.Clone(numbers)
	slices.Sort(sorted)
	for _, n := range slices.Compact(sorted) {
		moved, err := s.transfer(ctx, from, n, to, actor, true)
		switch {
		case err == nil:
			res.Done = append(res.Done, n)
			each[n] = moved
		case errors.Is(err, ErrTransferred):
			res.Skipped = append(res.Skipped, n)
		default:
			res.Failed[n], res.Errs[n] = err.Error(), err
		}
	}
	return res, each
}
