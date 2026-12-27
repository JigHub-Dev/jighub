package hoy

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Announcement es un anuncio de una organización que la persona sigue y de la que pidió aviso (docs/COMUNIDAD-WEB.md,
// «Discusiones de la organización»).
type Announcement struct {
	Project string // organización/proyecto del que salen sus discusiones
	Number  int
	Title   string // lo escribió otra persona: solo texto
	At      time.Time
}

// announcements junta los publicados en la ventana, lo más nuevo primero. Sin pedir el aviso no sale ninguno.
func (l *loader) announcements(ctx context.Context, user uuid.UUID, ids []uuid.UUID, out *Summary) error {
	rows, err := l.q.TodayAnnouncements(ctx, store.TodayAnnouncementsParams{UserID: user, Projects: ids,
		Since: pgtype.Timestamptz{Time: out.Since, Valid: true}, MaxRows: ListMax + 1})
	if err != nil {
		return fmt.Errorf("resumen del día: anuncios: %w", err) // idioma: no
	}
	out.MoreAnnouncements = len(rows) > ListMax
	for _, x := range rows[:min(len(rows), ListMax)] {
		if project := l.name(ctx, x.ProjectID); project != "" {
			out.Announcements = append(out.Announcements, Announcement{Project: project, Number: int(x.Number), Title: x.Title, At: x.CreatedAt.Time})
		}
	}
	return nil
}
