package issues

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/store"
)

// Las escrituras de D36: la regla se comprueba con la fila del issue bloqueada, en la misma transacción que la escritura.

// lockedRights bloquea la fila en la transacción de q y devuelve lo que actor puede hacer con el issue tal como está ahora.
func (s *Service) lockedRights(ctx context.Context, q store.Querier, p conv.Project, number int, actor conv.Actor, triage bool) (Rights, error) {
	row, err := q.LockIssue(ctx, store.LockIssueParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Rights{}, ErrNotFound
	} else if err != nil {
		return Rights{}, err
	}
	t := *s
	t.q = q
	return t.RightsOf(ctx, p, fromRow(row), actor, triage)
}

func (s *Service) inRow(ctx context.Context, p conv.Project, number int, actor conv.Actor, triage bool, write func(context.Context, store.Querier, Rights) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	q := store.New(tx)
	rights, err := s.lockedRights(in, q, p, number, actor, triage)
	if err != nil {
		return err
	}
	if err := write(in, q, rights); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ReopenAs reabre un issue si D36 deja a actor. `explained` es si con la petición llegó un comentario que diga qué sigue fallando.
func (s *Service) ReopenAs(ctx context.Context, p conv.Project, number int, actor conv.Actor, triage, explained bool) error {
	var row store.Issue
	var wasDuplicateOf int
	err := s.inRow(ctx, p, number, actor, triage, func(ctx context.Context, q store.Querier, r Rights) error {
		if r.Reopen != nil {
			return r.Reopen
		}
		if r.NeedsReason && !explained {
			return ErrAuthorReason
		}
		before, err := q.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: int32(number)})
		if err != nil {
			return err
		}
		wasDuplicateOf = fromRow(before).DuplicateOf
		// Reabrir lo propio desde fuera también ocupa sitio en el tope de abiertos del proyecto.
		if !triage && before.State == "closed" {
			if err := s.conv.CheckOpenIn(ctx, q, actor, p.ID, conv.WriteIssue); err != nil {
				return err
			}
		}
		row, err = q.ReopenIssue(ctx, store.ReopenIssueParams{ProjectID: p.ID, Number: int32(number)})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrState
		}
		return err
	})
	if err != nil {
		return err
	}
	return s.afterReopen(ctx, p, fromRow(row), actor, nil, landRef{}, wasDuplicateOf)
}

// SetTitleAs cambia el título si D36 deja a actor.
func (s *Service) SetTitleAs(ctx context.Context, p conv.Project, number int, actor conv.Actor, triage bool, title string) error {
	t, err := cleanTitle(title)
	if err != nil {
		return err
	}
	old, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	rights, err := s.RightsOf(ctx, p, old, actor, triage)
	if err != nil {
		return err
	}
	if rights.Rewrite != nil || old.Title == t {
		return rights.Rewrite
	}
	var notify func(context.Context)
	err = s.inRow(ctx, p, number, actor, triage, func(ctx context.Context, q store.Querier, r Rights) error {
		if r.Rewrite != nil {
			return r.Rewrite
		}
		var err error
		if notify, err = s.rename(ctx, q, p, number, actor, t); err != nil || notify == nil {
			return err
		}
		// Se cobra con el cambio: si no se guarda, no cuenta.
		return s.conv.ChargeIn(ctx, q.(*store.Queries), actor, p.ID, conv.WriteComment, len(t)) // inRow entrega *store.Queries
	})
	if err != nil {
		return err
	}
	if notify != nil {
		notify(ctx)
	}
	return nil
}

// TextGuard es la comprobación de D36 para conv.WithGuard: corre en la transacción que escribe la descripción (comment false) o un
// comentario del issue.
func (s *Service) TextGuard(p conv.Project, number int, actor conv.Actor, triage, comment bool) func(context.Context, store.Querier) error {
	return func(ctx context.Context, q store.Querier) error {
		r, err := s.lockedRights(ctx, q, p, number, actor, triage)
		if err != nil {
			return err
		}
		if comment {
			return r.EditComments
		}
		return r.Rewrite
	}
}
