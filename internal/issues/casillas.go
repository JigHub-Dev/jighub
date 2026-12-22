package issues

import (
	"context"
	"errors"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Convertir una casilla de la descripción en sub-issue (docs/diseno/CASILLA-A-SUB-ISSUE.md).

// ConvertTask abre un sub-issue de `parent` con el texto de la casilla número n de su descripción (en la revisión rev, la que
// vio quien pide) y deja «#N» delante de esa casilla. Todo va en la transacción que crea el issue: o pasa entero o no pasa
// nada. Se abre como a mano: mismo cupo y mismos avisos. Quién puede lo decide quien llama; aquí se vuelve a mirar, con la
// fila bloqueada, que actor pueda reescribir la descripción (D36).
//
// Con el issue ya abierto puede volver un error (el de dejar el hecho en las líneas de tiempo): Number distinto de 0 lo dice.
func (s *Service) ConvertTask(ctx context.Context, p conv.Project, parent int, actor conv.Actor, n, rev int, triage bool) (Issue, error) {
	par, err := s.Get(ctx, p, parent)
	if err != nil {
		return Issue{}, err
	}
	sub := Subject(p, parent)
	ctx = conv.WithGuard(ctx, s.TextGuard(p, parent, actor, triage, false))
	task, err := s.conv.PrepareTask(ctx, sub, n, rev)
	if err != nil {
		return Issue{}, err
	}
	created, err := s.Create(ctx, p, actor, CreateInput{
		Title: task.Title,
		// Orden de cerrojos: relaciones del proyecto, fila del padre (la regla), descripción y, ya en Create, el número y el cupo.
		Lock: func(ctx context.Context, q store.Querier) error {
			if err := q.LockIssueRelations(ctx, p.ID.String()); err != nil {
				return err
			}
			chain, err := q.IssueAncestors(ctx, par.ID)
			if err != nil {
				return err
			}
			if len(chain)+1 > MaxDepth {
				return ErrDepth
			}
			return s.conv.LockTask(ctx, q, task)
		},
		InTx: func(ctx context.Context, q store.Querier, number int) error {
			tx, ok := q.(*store.Queries)
			if !ok {
				return errors.New("issues: convertir una casilla necesita la transacción de Create")
			}
			child, err := tx.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: int32(number)})
			if err != nil {
				return err
			}
			if err := tx.SetIssueParent(ctx, store.SetIssueParentParams{ChildID: child.ID, ParentID: par.ID, CreatedBy: actor.Name}); err != nil {
				return err
			}
			return s.conv.LinkTask(ctx, tx, task, actor, number)
		},
	})
	if err != nil {
		return Issue{}, err
	}
	if err := s.relEvent(ctx, p, created.Number, actor, "sub_added", "parent", parent); err != nil {
		return created, err
	}
	return created, s.relEvent(ctx, p, parent, actor, "sub_added", "child", created.Number)
}
