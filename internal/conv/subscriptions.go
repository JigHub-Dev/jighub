package conv

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Suscripciones a un sujeto. Quien comenta, abre, es asignado o es mencionado queda suscrito solo (`Reason*`); cada persona
// puede silenciar el sujeto o volver a seguirlo. Un silencio nunca lo deshace un motivo automático: solo la propia persona.
//
// Qué cambia: los avisos de lo que pasa en el sujeto (cierre, reapertura, desbloqueo, respuestas) solo llegan a quien está
// suscrito. Quien silencia sigue recibiendo lo que se le dirige a él: ser asignado y las menciones directas.
//
// Solo los tipos que se registran con `Kind.Subscribable` guardan suscripciones (issues, discusiones y propuestas). En las
// discusiones, además, quien está suscrito recibe los comentarios nuevos (discusiones_seguir.go); en las propuestas, lo que
// pasa en ellas (seguidores.go). En las que ofrecen `Kind.MuteAll` (propuestas) la persona puede elegir que el silencio calle
// también lo dirigido a ella.

// Estados de una suscripción.
const (
	SubSubscribed = "subscribed"
	SubMuted      = "muted"
	// SubMutedAll silencia también las menciones y los pedidos de revisión. Solo en los tipos con `Kind.MuteAll`.
	SubMutedAll = "muted_all"
)

// Motivos de una suscripción.
const (
	ReasonManual   = "manual"
	ReasonAuthor   = "author"
	ReasonComment  = "comment"
	ReasonAssigned = "assigned"
	ReasonMention  = "mention"
)

// ErrBadSubscription es un estado de suscripción desconocido.
var ErrBadSubscription = errors.New("conv: la suscripción es «subscribed» o «muted»")

func (s *Service) subscribable(sub Subject) bool {
	k, ok := s.KindOf(sub.Kind)
	return ok && k.Subscribable
}

// AutoSubscribe suscribe a una persona por un motivo automático. No hace nada si ya tiene una fila (suscrita o silenciada) ni
// si el tipo de sujeto no guarda suscripciones.
func (s *Service) AutoSubscribe(ctx context.Context, sub Subject, userID uuid.UUID, reason string) error {
	return s.autoSubscribe(ctx, s.q, sub, userID, reason)
}

func (s *Service) autoSubscribe(ctx context.Context, q store.Querier, sub Subject, userID uuid.UUID, reason string) error {
	if !s.subscribable(sub) || userID == uuid.Nil {
		return nil
	}
	return q.AutoSubscribe(ctx, store.AutoSubscribeParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, UserID: userID, Reason: reason})
}

// SetSubscription es lo que elige la persona: suscribirse (SubSubscribed) o silenciar (SubMuted).
func (s *Service) SetSubscription(ctx context.Context, sub Subject, userID uuid.UUID, state string) error {
	if err := s.subjectOK(sub); err != nil {
		return err
	}
	if state != SubSubscribed && state != SubMuted && (state != SubMutedAll || !s.muteAll(sub)) {
		return ErrBadSubscription
	}
	if err := s.q.SetSubjectSubscription(ctx, store.SetSubjectSubscriptionParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, UserID: userID, State: state}); err != nil {
		return err
	}
	// Elegir de nuevo apaga «cada comentario»: quien lo quiere lo pide con SetEveryComment.
	if s.offersEveryComment(sub) {
		return s.markEveryComment(ctx, sub, userID, false)
	}
	return nil
}

// ClearSubscription quita la fila de la persona: ni suscrita ni silenciada. Vuelve a quedar suscrita si comenta, la asignan o
// la mencionan. Devuelve si había algo que quitar.
func (s *Service) ClearSubscription(ctx context.Context, sub Subject, userID uuid.UUID) (bool, error) {
	if err := s.subjectOK(sub); err != nil {
		return false, err
	}
	n, err := s.q.ClearSubjectSubscription(ctx, store.ClearSubjectSubscriptionParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, UserID: userID})
	return n > 0, err
}

// SubscriptionOf devuelve el estado de la persona: SubSubscribed, SubMuted o "" si no tiene fila.
func (s *Service) SubscriptionOf(ctx context.Context, sub Subject, userID uuid.UUID) (string, error) {
	st, err := s.q.GetSubjectSubscription(ctx, store.GetSubjectSubscriptionParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return st, err
}

// Subscribers son las personas suscritas al sujeto (las silenciadas no entran).
func (s *Service) Subscribers(ctx context.Context, sub Subject) ([]uuid.UUID, error) {
	return s.q.SubjectSubscribers(ctx, store.SubjectSubscribersParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
}

// Muted dice si la persona silenció el sujeto.
func (s *Service) Muted(ctx context.Context, sub Subject, userID uuid.UUID) (bool, error) {
	return s.isMuted(ctx, s.q, sub, userID)
}

func (s *Service) isMuted(ctx context.Context, q store.Querier, sub Subject, userID uuid.UUID) (bool, error) {
	return q.IsSubjectMuted(ctx, store.IsSubjectMutedParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, UserID: userID})
}
