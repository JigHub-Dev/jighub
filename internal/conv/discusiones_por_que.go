package conv

// «Por qué me avisan» de una discusión, para la persona o el agente que la mira: en la ficha, la API, MCP y `jh`.

import (
	"cmp"
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/textos"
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
	return s.WhyNotifiedIn(ctx, sub, userID, idioma.ES)
}

// WhyNotifiedIn es WhyNotified con las frases en el idioma l: la web pide el de quien mira; la API y jh, español.
func (s *Service) WhyNotifiedIn(ctx context.Context, sub Subject, userID uuid.UUID, l idioma.Lengua) (string, []string, error) {
	lc := idioma.Con(ctx, string(l))
	var state, reason string
	var topics []string
	var watching, orgAnnouncements bool
	var errTopics, errAnnounce error
	n, errKey := strconv.ParseInt(sub.Key, 10, 32)
	// Van juntas (db.Juntas); con la conversación silenciada o dejada, lo demás no se usa.
	if err := db.Juntas(ctx,
		func(ctx context.Context) error {
			err := db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT state, reason FROM conv_subscriptions
		WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND user_id = $4`,
				sub.Project.ID, sub.Kind, sub.Key, userID).Scan(&state, &reason)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		},
		func(ctx context.Context) error {
			if errKey == nil {
				topics, errTopics = s.whyTopics(ctx, sub.Project.ID, int32(n), userID, l)
			}
			return nil
		},
		func(ctx context.Context) error {
			if errKey != nil {
				return nil
			}
			err := db.Joined{Pool: s.pool}.QueryRow(ctx, whyAnnouncementSQL, sub.Project.ID, int32(n), userID).Scan(&watching, &orgAnnouncements)
			if !errors.Is(err, pgx.ErrNoRows) {
				errAnnounce = err
			}
			return nil
		},
	); err != nil {
		return "", nil, err
	}
	if state != "" && state != SubSubscribed {
		return state, []string{textos.IssuesDConvSilenciada.T(lc)}, nil
	}
	var why []string
	if state == SubSubscribed {
		why = append(why, followedBecause(reason).T(lc))
	}
	if errKey != nil {
		return state, why, nil
	}
	if err := cmp.Or(errTopics, errAnnounce); err != nil {
		return "", nil, err
	}
	why = append(why, topics...)
	if watching {
		why = append(why, textos.IssuesDConvAnuncioObservas.T(lc))
	}
	if orgAnnouncements {
		why = append(why, textos.IssuesDConvAnuncioOrg.T(lc))
	}
	return state, why, nil
}

// followedBecause es la frase del motivo guardado de la suscripción.
func followedBecause(reason string) idioma.Texto {
	switch reason {
	case ReasonAuthor:
		return textos.IssuesDConvPorqueAbriste
	case ReasonComment:
		return textos.IssuesDConvPorqueComentaste
	case ReasonMention:
		return textos.IssuesDConvPorqueMencionaron
	case ReasonAssigned:
		return textos.IssuesDConvPorqueAsignaron
	}
	return textos.IssuesDConvPorquePediste
}
