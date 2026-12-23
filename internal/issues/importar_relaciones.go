package issues

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Relaciones que trae una importación. Se escriben como las de SetParent y AddBlocker, con las mismas reglas, pero la
// entrada de la línea de tiempo va sin pasar por conv: importar no avisa, no dispara webhooks ni ejecuta reglas.

// ErrHasParent: al importar no se cambia el padre que un issue ya tiene.
var ErrHasParent = errors.New("ese issue ya cuelga de otro, y al importar no se cambia")

// ImportRelation pone una relación entre dos issues del proyecto: con parent, `from` cuelga de `to`; sin él, `from`
// bloquea a `to`. added es falso si ya estaba así.
func (s *Service) ImportRelation(ctx context.Context, p conv.Project, parent bool, from, to int, by string) (added bool, err error) {
	a, b, err := s.pair(ctx, p, from, to)
	if err != nil {
		return false, err
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		added = false
		if err := q.LockIssueRelations(ctx, p.ID.String()); err != nil {
			return err
		}
		kind, relFrom, relTo := "dep_added", "blocks", "blocked_by"
		if parent {
			kind, relFrom, relTo = "sub_added", "parent", "child"
			if pr, err := q.IssueParentRef(ctx, a.ID); err == nil {
				if pr.ID == b.ID {
					return nil
				}
				return ErrHasParent
			} else if !isNoRows(err) {
				return err
			}
			chain, err := q.IssueAncestors(ctx, b.ID) // el padre y sus ancestros
			if err != nil {
				return err
			}
			for _, x := range chain {
				if x.ID == a.ID {
					return ErrParentCycle
				}
			}
			h, err := q.IssueSubtreeHeight(ctx, a.ID)
			if err != nil {
				return err
			}
			if len(chain)+int(h) > MaxDepth {
				return ErrDepth
			}
			if err := q.SetIssueParent(ctx, store.SetIssueParentParams{ChildID: a.ID, ParentID: b.ID, CreatedBy: by}); err != nil {
				return err
			}
		} else {
			cyc, err := q.IssueBlockReaches(ctx, store.IssueBlockReachesParams{Column1: b.ID, Column2: a.ID})
			if err != nil {
				return err
			}
			if cyc {
				return ErrBlockCycle
			}
			n, err := q.AddIssueBlock(ctx, store.AddIssueBlockParams{BlockerID: a.ID, BlockedID: b.ID, CreatedBy: by})
			if err != nil || n == 0 {
				return err
			}
		}
		added = true
		now := time.Now()
		if err := s.importEvent(ctx, q, p, Subject(p, from), kind, by, map[string]any{"rel": relFrom, "n": to}, now); err != nil {
			return err
		}
		return s.importEvent(ctx, q, p, Subject(p, to), kind, by, map[string]any{"rel": relTo, "n": from}, now)
	})
	return added && err == nil, err
}

// ImportDuplicate anota que `number`, ya cerrado al importarlo, es un duplicado de `original`. No toca uno abierto ni uno que
// aquí se haya cerrado por otro motivo. added es falso si no cambió nada.
func (s *Service) ImportDuplicate(ctx context.Context, p conv.Project, number, original int) (added bool, err error) {
	if number == original {
		return false, ErrSelfRelation
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		of := int32(original)
		n, err := q.SetImportedDuplicate(ctx, store.SetImportedDuplicateParams{ProjectID: p.ID, Number: int32(number), DuplicateOf: &of})
		added = n > 0
		return err
	})
	return added && err == nil, err
}

// BlockerNumbers devuelve, por issue, los números de los issues de su mismo proyecto que lo bloquean.
func (s *Service) BlockerNumbers(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]int, error) {
	rows, err := s.q.ExportBlockers(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID][]int{}
	for _, x := range rows {
		out[x.BlockedID] = append(out[x.BlockedID], int(x.BlockerNumber))
	}
	return out, nil
}
