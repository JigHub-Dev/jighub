package conv

// Silenciar desde un aviso: «no quiero saber más de esto», sin ir a la conversación. Vale para «Para mirar», la API, `jh` y
// /mcp. Es la misma suscripción «silenciada» de la ficha del issue, la propuesta o la discusión.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// ErrNoThread: el aviso no es de una conversación que se pueda silenciar (un cambio, un incidente, un resumen…).
var ErrNoThread = errors.New("conv: ese aviso no es de una conversación que se pueda silenciar")

// Silenceable dice si de ese tipo de asunto se puede dejar de recibir avisos.
func (s *Service) Silenceable(kind string) bool { return s.subscribable(Subject{Kind: kind}) }

// noticeThread es la conversación de un aviso de la persona: el de otra no existe.
func (s *Service) noticeThread(ctx context.Context, userID uuid.UUID, k notify.Key) (Subject, error) {
	var sub Subject
	if k.Mention != uuid.Nil {
		n, err := s.q.GetNotice(ctx, store.GetNoticeParams{ID: k.Mention, RecipientUserID: &userID})
		if err != nil {
			return sub, err
		}
		sub = Subject{Project: Project{ID: n.ProjectID}, Kind: n.SubjectKind, Key: n.SubjectKey}
	} else {
		n, err := s.q.GetNotification(ctx, store.GetNotificationParams{ID: k.ID, UserID: userID})
		if err != nil {
			return sub, err
		}
		var d struct {
			Number int `json:"number"`
		}
		if n.Kind != string(notify.KindProposal) || n.ProjectID == nil || json.Unmarshal(n.Detail, &d) != nil || d.Number <= 0 {
			return sub, ErrNoThread
		}
		sub = Subject{Project: Project{ID: *n.ProjectID}, Kind: "proposal", Key: strconv.Itoa(d.Number)}
	}
	if !s.subscribable(sub) {
		return sub, ErrNoThread
	}
	return sub, nil
}

// MuteNotice silencia la conversación de un aviso propio, o le quita el silencio. Al silenciar cierra ese aviso y las demás
// novedades sin leer de lo que se seguía ahí; las menciones y los pedidos de revisión se quedan.
func (s *Service) MuteNotice(ctx context.Context, userID uuid.UUID, k notify.Key, mute bool) error {
	sub, err := s.noticeThread(ctx, userID, k)
	if err != nil {
		return err
	}
	state, err := s.SubscriptionOf(ctx, sub, userID)
	if err != nil {
		return err
	}
	muted := state == SubMuted || state == SubMutedAll
	if !mute {
		if muted {
			_, err = s.ClearSubscription(ctx, sub, userID)
		}
		return err
	}
	if !muted { // «muted_all» se queda como está: es más silencio, no menos
		if err := s.SetSubscription(ctx, sub, userID, SubMuted); err != nil {
			return err
		}
	}
	if err := notify.Done(ctx, s.q, userID, k); err != nil {
		return err
	}
	rows, err := s.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &userID, Limit: 500})
	if err != nil {
		return err
	}
	var same []notify.Key
	for _, n := range rows {
		if !n.ReadAt.Valid && strings.HasPrefix(n.Kind, "follow_") && n.ProjectID == sub.Project.ID && n.SubjectKind == sub.Kind && n.SubjectKey == sub.Key {
			same = append(same, notify.Key{Mention: n.ID})
		}
	}
	return notify.DoneAll(ctx, s.q, userID, same)
}
