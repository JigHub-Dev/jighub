package community

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
)

// SetSecurityReportSpam anota, o quita con spam en falso, que un reporte de seguridad se descartó como spam
// (COMUNIDAD §6.7). Cuenta en quien responde de quien lo envió, como un comentario marcado como spam.
func (s *Service) SetSecurityReportSpam(ctx context.Context, reporter, project, report uuid.UUID, spam bool, by *uuid.UUID) error {
	if reporter == uuid.Nil {
		return nil
	}
	u, err := s.q.GetUser(ctx, reporter)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	root := Root(u)
	tag, err := (db.Joined{Pool: s.pool}).Exec(ctx,
		`DELETE FROM reputation_marks WHERE user_id = $1 AND kind = 'spam' AND project_id = $2 AND ref = $3`,
		root, project, report.String())
	if err != nil {
		return err
	}
	if spam {
		return s.AddMark(ctx, root, "spam", -10, &project, report.String(), "Reporte de seguridad descartado como spam", by) // idioma: no
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	_, err = s.RecomputeReputation(ctx, root)
	return err
}
