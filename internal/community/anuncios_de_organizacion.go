package community

// Avisos de los anuncios de una organización (docs/COMUNIDAD-WEB.md, «Discusiones de la organización»). Seguir no avisa:
// quien sigue a una organización pide aparte que le avisen de sus anuncios, y viene apagado. El aviso lo manda
// conv/anuncios.go y solo llega a quien puede leer el proyecto del que salen sus discusiones.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
)

// SetOrgAnnouncements pide o deja de pedir el aviso. Sin seguir a la organización no hace nada; dejar de seguirla lo quita.
func (s *Service) SetOrgAnnouncements(ctx context.Context, follower, orgID uuid.UUID, on bool) error {
	_, err := db.Joined{Pool: s.pool}.Exec(ctx, `UPDATE follows SET announcements = $3 WHERE follower_id = $1 AND followee_org_id = $2`, follower, orgID, on)
	return err
}

// OrgAnnouncements dice si la persona pidió el aviso de los anuncios de la organización.
func (s *Service) OrgAnnouncements(ctx context.Context, follower, orgID uuid.UUID) (bool, error) {
	var on bool
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT announcements FROM follows WHERE follower_id = $1 AND followee_org_id = $2`, follower, orgID).Scan(&on)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return on, err
}
