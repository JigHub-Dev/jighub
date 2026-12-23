package conv

// «Por qué me avisan» de una discusión, para la persona o el agente que la mira: en la ficha, la API, MCP y `jh`.

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// El anuncio llega además sin seguir la discusión (anuncios.go): por observar el proyecto con «todo» o por haber pedido los
// anuncios de su organización.
const whyAnnouncementSQL = `
SELECT EXISTS (SELECT 1 FROM project_subscriptions s
           WHERE s.project_id = d.project_id AND s.user_id = $3 AND s.explicit AND s.level = 'todo'),
       EXISTS (SELECT 1 FROM org_discussions od
           JOIN follows f ON f.followee_org_id = od.org_id AND f.announcements AND f.follower_id = $3
           WHERE od.project_id = d.project_id
             AND NOT EXISTS (SELECT 1 FROM project_subscriptions m
                 WHERE m.project_id = d.project_id AND m.user_id = $3 AND m.level = 'silencio'))
FROM discussions d JOIN discussion_categories c ON c.id = d.category_id AND c.kind = 'anuncio'
WHERE d.project_id = $1 AND d.number = $2`

// WhyNotified devuelve el estado de la cuenta en la discusión sub (SubSubscribed, SubMuted o "") y, en frases, por qué le
// llegan avisos de ella. No comprueba permisos: quien llama ya la está leyendo.
func (s *Service) WhyNotified(ctx context.Context, sub Subject, userID uuid.UUID) (string, []string, error) {
	var state, reason string
	err := s.pool.QueryRow(ctx, `SELECT state, reason FROM conv_subscriptions
		WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND user_id = $4`,
		sub.Project.ID, sub.Kind, sub.Key, userID).Scan(&state, &reason)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
	}
	if state != "" && state != SubSubscribed {
		return state, []string{"La silenciaste: solo te avisamos si te mencionan con tu nombre."}, nil
	}
	var why []string
	if state == SubSubscribed {
		why = append(why, "Te llegan los comentarios nuevos porque "+followedBecause(reason)+".")
	}
	n, err := strconv.ParseInt(sub.Key, 10, 32)
	if err != nil {
		return state, why, nil
	}
	topics, err := s.whyTopics(ctx, sub.Project.ID, int32(n), userID)
	if err != nil {
		return "", nil, err
	}
	why = append(why, topics...)
	var watching, orgAnnouncements bool
	err = s.pool.QueryRow(ctx, whyAnnouncementSQL, sub.Project.ID, int32(n), userID).Scan(&watching, &orgAnnouncements)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
	}
	if watching {
		why = append(why, "Es un anuncio y observas este proyecto con todos los avisos.")
	}
	if orgAnnouncements {
		why = append(why, "Es un anuncio y pediste los anuncios de la organización.")
	}
	return state, why, nil
}

// followedBecause completa «porque …» con el motivo guardado de la suscripción.
func followedBecause(reason string) string {
	switch reason {
	case ReasonAuthor:
		return "la abriste"
	case ReasonComment:
		return "comentaste en ella"
	case ReasonMention:
		return "te mencionaron"
	case ReasonAssigned:
		return "te la asignaron"
	}
	return "pediste seguirla"
}
