package conv

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/md"
	"jighub/internal/store"
)

// Avisos a quien sigue un sujeto (subscriptions.go). Van a «Para mirar» y a /avisos y salen por correo y al teléfono como los
// demás de la conversación; al enviar se comprueba que la persona lo siga todavía.

// Tipos de aviso a quien sigue.
const (
	NoticeFollowComment  = "follow_comment"
	NoticeFollowVersion  = "follow_version"
	NoticeFollowMerged   = "follow_merged"
	NoticeFollowClosed   = "follow_closed"
	NoticeFollowApproved = "follow_approved"
	NoticeFollowChanges  = "follow_changes"
)

// ErrBadFollowNotice es un tipo de aviso a quien sigue que no existe.
var ErrBadFollowNotice = errors.New("conv: tipo de aviso a quien sigue desconocido")

// FollowNotice es lo que se le cuenta a quien sigue un sujeto.
type FollowNotice struct {
	Kind      string      // NoticeFollow…
	CommentID *uuid.UUID  // el comentario del que se avisa; nil si no es de un comentario
	Excerpt   string      // texto que acompaña al aviso
	Except    []uuid.UUID // quienes ya recibieron otro aviso de lo mismo
}

// NotifyFollowers avisa a quienes siguen sub, menos a actor y a Except. No llega a quien silenció el sujeto, a quien ya no lee
// el proyecto ni a quien lo tiene bloqueado o pasa de los topes; un comentario que ya le avisó por mención o respuesta no avisa
// otra vez, y sin leer hay como mucho un aviso de comentarios por sujeto.
func (s *Service) NotifyFollowers(ctx context.Context, sub Subject, actor Actor, n FollowNotice) error {
	switch n.Kind {
	case NoticeFollowComment, NoticeFollowVersion, NoticeFollowMerged, NoticeFollowClosed, NoticeFollowApproved, NoticeFollowChanges:
	default:
		return ErrBadFollowNotice
	}
	if !s.subscribable(sub) {
		return nil
	}
	skip := map[uuid.UUID]bool{}
	for _, id := range n.Except {
		skip[id] = true
	}
	if actor.UserID != nil {
		skip[*actor.UserID] = true
	}
	excerpt := md.Excerpt(n.Excerpt, 160)
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		ids, err := q.SubjectSubscribers(ctx, store.SubjectSubscribersParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil {
			return err
		}
		for _, id := range ids {
			if skip[id] || !s.reads(ctx, id, sub.Project.ID) {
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
			if n.Kind == NoticeFollowComment {
				unread, err := q.HasUnreadFollowNotice(ctx, store.HasUnreadFollowNoticeParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Kind: n.Kind, UserID: id})
				if err != nil {
					return err
				}
				if unread {
					continue
				}
			}
			to := id
			if _, err := s.notice(ctx, q, actor, outgoing{InsertNoticeParams: store.InsertNoticeParams{
				RecipientUserID: &to, ProjectID: sub.Project.ID, Kind: n.Kind, SubjectKind: sub.Kind, SubjectKey: sub.Key,
				CommentID: n.CommentID, FromName: actor.Name, Excerpt: excerpt,
			}}); err != nil {
				return err
			}
		}
		return nil
	})
}

// Muters son quienes silenciaron el sujeto, del todo o no.
func (s *Service) Muters(ctx context.Context, sub Subject) ([]uuid.UUID, error) {
	return s.q.SubjectMuters(ctx, store.SubjectMutersParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
}

func (s *Service) muteAll(sub Subject) bool {
	k, ok := s.KindOf(sub.Kind)
	return ok && k.MuteAll
}

// silencedAll dice si el aviso es de algo dirigido a la persona (mención o revisión pedida) en un sujeto que ella eligió
// silenciar del todo (SubMutedAll). El silencio corriente no lo calla.
func (s *Service) silencedAll(ctx context.Context, q *store.Queries, n store.InsertNoticeParams) (bool, error) {
	if n.RecipientUserID == nil || n.Kind != "mention" && n.Kind != "review_request" {
		return false, nil
	}
	if k, ok := s.KindOf(n.SubjectKind); !ok || !k.MuteAll {
		return false, nil
	}
	state, err := q.GetSubjectSubscription(ctx, store.GetSubjectSubscriptionParams{ProjectID: n.ProjectID, SubjectKind: n.SubjectKind, SubjectKey: n.SubjectKey, UserID: *n.RecipientUserID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return state == SubMutedAll, err
}
