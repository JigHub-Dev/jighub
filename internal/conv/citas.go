package conv

// Citas nuevas a otro proyecto: se cuentan al gancho (Kind «cited») para quien avise fuera. Quién puede enterarse lo decide
// quien recibe: aquí se cuenta toda.

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/db"
)

type foreignRef struct {
	refTarget
	org uuid.UUID
}

// cited va dentro de la transacción del texto, cada aviso en su punto de salvaguarda: si falla, el texto entra igual.
func (s *Service) cited(ctx context.Context, sub Subject, actor Actor, commentID *uuid.UUID, news []foreignRef) {
	if s.hook == nil {
		return
	}
	for _, r := range news {
		o := Occurrence{Subject: sub, Actor: actor, Kind: "cited", CommentID: commentID,
			Data: map[string]any{"target_project": r.project, "target_kind": r.kind, "target_key": r.key}}
		tell := func(ctx context.Context) error {
			tx, ok := db.TxFrom(ctx)
			if !ok {
				s.occurred(ctx, o)
				return nil
			}
			sp, err := tx.Begin(ctx)
			if err != nil {
				return err
			}
			in, end := db.WithTx(ctx, sp)
			defer end()
			s.occurred(in, o)
			if _, err := sp.Exec(in, "SELECT 1"); err != nil {
				_ = sp.Rollback(in)
				return err
			}
			return sp.Commit(in)
		}
		var err error
		if r.org == sub.Project.OrgID {
			err = tell(ctx)
		} else {
			err = db.Seeing(ctx, r.org, "avisar a un proyecto de otra organización de que lo citan", tell)
		}
		if err != nil {
			slog.WarnContext(ctx, "citas: no se pudo avisar", "error", err)
		}
	}
}
