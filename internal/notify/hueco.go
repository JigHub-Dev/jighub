package notify

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
)

// HasRoom dice si un envío de esa clase cabe todavía en el cupo de hoy, sin reservarlo. Sirve para contestar lo mismo a
// todo el mundo antes de decidir si hay correo que mandar (alta y recuperación).
func (m *Mailer) HasRoom(ctx context.Context, class Class) (bool, error) {
	if m.Cfg.DailyLimit <= 0 {
		return true, nil
	}
	sent, err := m.Q.MailSentOn(ctx, pgtype.Date{Time: m.now().UTC(), Valid: true})
	return int(sent) < m.ceiling(class), err
}
