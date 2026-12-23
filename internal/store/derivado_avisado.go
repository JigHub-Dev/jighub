package store

import (
	"context"

	"github.com/google/uuid"
)

// ClaimDerivedNotice (a mano, sin sqlc) apunta que se avisa al original de este derivado; 0 filas: ya se había avisado.
func (q *Queries) ClaimDerivedNotice(ctx context.Context, project uuid.UUID) (int64, error) {
	tag, err := q.db.Exec(ctx, "UPDATE projects SET derived_announced_at = now() WHERE id = $1 AND derived_announced_at IS NULL", project)
	return tag.RowsAffected(), err
}
