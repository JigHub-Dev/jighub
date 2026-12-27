package community

// El anuncio de un proyecto: una línea corta con fecha de fin que sale arriba de sus páginas a quien puede leerlo, como el
// de una organización a sus miembros (accounts/aviso_org.go). Hay uno como mucho. Publicarlo y quitarlo pide
// project.settings; quien llama ya lo comprobó.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/aviso"
	"jighub/internal/campoerr"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Días que dura el anuncio si no se dice otra cosa, y como mucho.
const (
	ProjectNoticeDays    = 7
	MaxProjectNoticeDays = 30
)

// ProjectNotice es el anuncio de un proyecto.
type ProjectNotice struct {
	ID           uuid.UUID
	Text         string
	Starts, Ends time.Time
}

// ProjectNotice es el anuncio a la vista; ok en false si no hay. Quien llama ya comprobó que se puede leer el proyecto.
func (s *Service) ProjectNotice(ctx context.Context, projectID uuid.UUID) (ProjectNotice, bool, error) {
	n, err := db.Once(ctx, "community.ProjectNotice", projectID, func() (n ProjectNotice, err error) {
		err = db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT id, body, starts_at, ends_at FROM project_announcements
 WHERE project_id = $1 AND starts_at <= now() AND ends_at > now()`, projectID).Scan(&n.ID, &n.Text, &n.Starts, &n.Ends)
		return n, err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ProjectNotice{}, false, nil
	}
	if err != nil {
		return ProjectNotice{}, false, err
	}
	return n, true, nil
}

// SetProjectNotice publica el anuncio en lugar del que hubiera, desde ahora y durante days días (0: ProjectNoticeDays). Si
// quien administra la instalación retiró los textos del proyecto, no se publica.
func (s *Service) SetProjectNotice(ctx context.Context, projectID uuid.UUID, text string, days int) (ProjectNotice, error) {
	if days == 0 {
		days = ProjectNoticeDays
	}
	if days < 1 || days > MaxProjectNoticeDays {
		return ProjectNotice{}, campoerr.Con(userError{textos.ComunidadDominioAnuncioDura}, campoerr.Dato{Field: "days", Min: 1, Max: MaxProjectNoticeDays})
	}
	now := time.Now()
	out := ProjectNotice{Starts: now, Ends: now.AddDate(0, 0, days)}
	var err error
	if out.Text, err = aviso.Check(text, out.Starts, out.Ends, now); err != nil {
		bad := err
		return ProjectNotice{}, campoerr.Con(userData(func(ctx context.Context) string { return strings.TrimSuffix(idioma.Mensaje(ctx, bad), ".") }), campoerr.Dato{Field: "text", Expected: "el texto del anuncio"}) // idioma: no
	}
	err = s.pool.QueryRow(ctx, `INSERT INTO project_announcements (project_id, body, starts_at, ends_at)
SELECT $1::uuid, $2::text, $3::timestamptz, $4::timestamptz
 WHERE NOT EXISTS (SELECT 1 FROM moderation_actions m WHERE m.text_project_id = $1::uuid AND m.undone_at IS NULL)
ON CONFLICT (project_id) DO UPDATE SET id = excluded.id, body = excluded.body, starts_at = excluded.starts_at, ends_at = excluded.ends_at
RETURNING id`, projectID, out.Text, out.Starts, out.Ends).Scan(&out.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProjectNotice{}, userError{textos.ComunidadDominioAnuncioRetirados}
	}
	if err != nil {
		return ProjectNotice{}, err
	}
	return out, nil
}

// ClearProjectNotice quita el anuncio; removed en false si no había.
func (s *Service) ClearProjectNotice(ctx context.Context, projectID uuid.UUID) (removed bool, err error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM project_announcements WHERE project_id = $1`, projectID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}
