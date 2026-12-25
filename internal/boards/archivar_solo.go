package boards

import (
	"context"
	"errors"

	"jighub/internal/db"
)

// Archivar solo: un tablero puede sacar de sus vistas lo que lleva cerrado más de N días (docs/TABLEROS.md, «Archivar
// solo»). Se aplica al leerlo (Reconcile), como las demás reglas pendientes.

// MaxArchiveAfterDays es el plazo más largo que se puede pedir.
const MaxArchiveAfterDays = 365

// ErrArchiveDays dice que el plazo no sirve.
var ErrArchiveDays = errors.New("el plazo para archivar solo va de 1 a 365 días, o 0 para no archivar")

// ValidArchiveAfter dice si days sirve como plazo (0: apagado).
func ValidArchiveAfter(days int) bool { return days >= 0 && days <= MaxArchiveAfterDays }

// SetArchiveAfter fija el plazo; 0 lo apaga. No devuelve a la vista lo ya archivado.
func (s *Service) SetArchiveAfter(ctx context.Context, b Board, days int) (Board, error) {
	if err := s.open(b); err != nil {
		return b, err
	}
	if !ValidArchiveAfter(days) {
		return b, ErrArchiveDays
	}
	if _, err := (db.Joined{Pool: s.pool}).Exec(ctx, `UPDATE boards SET archive_after_days = $2, updated_at = now() WHERE id = $1`, b.ID, days); err != nil {
		return b, err
	}
	b.ArchiveAfterDays = days
	return b, nil
}

// archiveOld archiva lo que ya cumplió el plazo. Cuenta desde lo último entre cerrarse el issue, entrar al tablero y
// devolverse a la vista: así, lo cerrado que alguien añade o rescata a propósito no desaparece al momento.
func (s *Service) archiveOld(ctx context.Context, b Board) error {
	if b.ArchiveAfterDays <= 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE board_items bi SET archived_at = now() FROM issues i
WHERE bi.board_id = $1 AND bi.archived_at IS NULL AND i.project_id = bi.project_id AND i.number = bi.issue_number
  AND i.state = 'closed' AND i.closed_at IS NOT NULL AND GREATEST(i.closed_at, bi.added_at, bi.unarchived_at) < $2`,
		b.ID, s.Now().AddDate(0, 0, -b.ArchiveAfterDays))
	return err
}
