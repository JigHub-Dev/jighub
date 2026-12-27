package community

// La imagen de una organización. Quién la ve o la cambia lo decide quien llama.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/avatar"
	"jighub/internal/db"
)

// SetOrgImage guarda la imagen ya recodificada; nil la quita.
func (s *Service) SetOrgImage(ctx context.Context, orgID uuid.UUID, p *avatar.Photo) error {
	if p == nil {
		_, err := s.pool.Exec(ctx, `DELETE FROM org_images WHERE org_id = $1`, orgID)
		return err
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO org_images (org_id, hash, content_type, large, small) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (org_id) DO UPDATE SET hash = excluded.hash, content_type = excluded.content_type,
			large = excluded.large, small = excluded.small, updated_at = now()`, orgID, p.Hash, p.ContentType, p.Large, p.Small)
	return err
}

// OrgImageHash es la marca de la imagen puesta; vacía si no hay.
func (s *Service) OrgImageHash(ctx context.Context, orgID uuid.UUID) (string, error) {
	var hash string
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT hash FROM org_images WHERE org_id = $1`, orgID).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return hash, err
}

// OrgImageHashes son las marcas de todas las imágenes puestas, por slug.
func (s *Service) OrgImageHashes(ctx context.Context) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT o.slug, i.hash FROM org_images i JOIN organizations o ON o.id = i.org_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var slug, hash string
		if err := rows.Scan(&slug, &hash); err != nil {
			return nil, err
		}
		m[slug] = hash
	}
	return m, rows.Err()
}

// OrgImage son los bytes de la imagen grande y su tipo; data es nil si no hay.
func (s *Service) OrgImage(ctx context.Context, orgID uuid.UUID) (hash, contentType string, data []byte, err error) {
	err = s.pool.QueryRow(ctx, `SELECT hash, content_type, large FROM org_images WHERE org_id = $1`, orgID).Scan(&hash, &contentType, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil, nil
	}
	return hash, contentType, data, err
}
