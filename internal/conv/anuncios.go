package conv

// Aviso de un anuncio nuevo a quien observa el proyecto con «todo» y, si el proyecto es el de las discusiones de una
// organización, a quien la sigue y pidió sus anuncios (community/anuncios_de_organizacion.go). Va a «Para mirar» y al correo,
// con las novedades de lo que se sigue; no al teléfono. Las demás discusiones no avisan.

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// NoticeAnnouncement es el tipo de ese aviso.
const NoticeAnnouncement = "announcement"

const (
	announceTimeout = 30 * time.Second
	announceMax     = 2000 // personas avisadas por anuncio
)

// El anuncio a la vista y a quién le toca: quien observa el proyecto con «todo» y quien sigue a la organización de la que es
// el proyecto de discusiones y pidió sus anuncios; una vez cada uno. La categoría dice si es un anuncio.
const announceRecipientsSQL = `
SELECT u.id, d.title
FROM discussions d
JOIN discussion_categories c ON c.id = d.category_id AND c.kind = 'anuncio'
JOIN LATERAL (
    SELECT s.user_id FROM project_subscriptions s WHERE s.project_id = d.project_id AND s.explicit AND s.level = 'todo'
    UNION
    SELECT f.follower_id FROM org_discussions od JOIN follows f ON f.followee_org_id = od.org_id AND f.announcements
    WHERE od.project_id = d.project_id
      -- Quien puso ese proyecto en «silencio» no recibe nada de él.
      AND NOT EXISTS (SELECT 1 FROM project_subscriptions m WHERE m.project_id = d.project_id AND m.user_id = f.follower_id AND m.level = 'silencio')
) w ON true
JOIN users u ON u.id = w.user_id AND u.kind = 'person' AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
WHERE d.project_id = $1 AND d.number = $2 AND NOT d.hidden
  -- De la discusión de una versión no llega un segundo aviso a quien ya pidió el de versiones.
  AND (d.release_id IS NULL OR NOT EXISTS (SELECT 1 FROM release_watches w
        WHERE w.project_id = d.project_id AND w.user_id = u.id AND w.marker = ''))
ORDER BY u.id LIMIT $3`

// noticeAnnouncement avisa de la discusión recién abierta, si es un anuncio. Un fallo se anota y no deshace la discusión.
func (s *Service) noticeAnnouncement(ctx context.Context, sub Subject, actor Actor) {
	if sub.Kind != "discussion" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), announceTimeout)
	defer cancel()
	if err := s.notifyAnnouncement(ctx, sub, actor); err != nil {
		slog.WarnContext(ctx, "no se pudo avisar del anuncio a quienes observan", "proyecto", sub.Project.ID, "discusión", sub.Key, "error", err)
	}
}

// notifyAnnouncement no llega a quien publica, a quien ya no lee el proyecto, a quien silenció a ese agente ni con un bloqueo
// de por medio.
func (s *Service) notifyAnnouncement(ctx context.Context, sub Subject, actor Actor) error {
	n, err := strconv.ParseInt(sub.Key, 10, 32)
	if err != nil {
		return nil
	}
	rows, err := s.pool.Query(ctx, announceRecipientsSQL, sub.Project.ID, int32(n), announceMax)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []uuid.UUID
	var title string
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id, &title); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return err
	}
	rows.Close()
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		for _, id := range ids {
			if actor.UserID != nil && *actor.UserID == id || !s.reads(ctx, id, sub.Project.ID) {
				continue
			}
			if actor.Kind == "agent" {
				muted, err := q.IsAgentMuted(ctx, store.IsAgentMutedParams{UserID: id, Agent: actor.Name})
				if err != nil {
					return err
				}
				if muted {
					continue
				}
			}
			to := id
			if _, err := s.notice(ctx, q, actor, outgoing{InsertNoticeParams: store.InsertNoticeParams{
				RecipientUserID: &to, ProjectID: sub.Project.ID, Kind: NoticeAnnouncement, SubjectKind: sub.Kind, SubjectKey: sub.Key,
				FromName: actor.Name, Excerpt: title,
			}}); err != nil {
				return err
			}
		}
		return nil
	})
}
