package proposals

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Seguir o silenciar una propuesta. Quien la abre, comenta, es mencionado o recibe un pedido de revisión queda siguiéndola;
// lo que elija la persona gana a eso. Quién puede leer el proyecto para seguirla lo decide quien llama con authz.

// followTimeout es lo más que dura avisar a quienes siguen una propuesta.
const followTimeout = 30 * time.Second

// FollowKind es qué pasó, para avisar a quienes siguen la propuesta.
type FollowKind string

// Lo que se le cuenta a quien sigue una propuesta.
const (
	FollowComment          FollowKind = conv.NoticeFollowComment
	FollowVersion          FollowKind = conv.NoticeFollowVersion
	FollowMerged           FollowKind = conv.NoticeFollowMerged
	FollowClosed           FollowKind = conv.NoticeFollowClosed
	FollowApproved         FollowKind = conv.NoticeFollowApproved // visto bueno
	FollowChangesRequested FollowKind = conv.NoticeFollowChanges  // piden cambios
)

// NotifyFollowers avisa a quienes siguen la propuesta number de p de que actor hizo kind. except son las cuentas que ya
// recibieron otro aviso de lo mismo. Nunca avisa a actor, a quien la silenció ni a quien ya no lee el proyecto; los bloqueos y
// topes son los de la conversación, y no apila avisos iguales sin leer.
func (s *Service) NotifyFollowers(ctx context.Context, p store.Project, number int, actor conv.Actor, kind FollowKind, except ...uuid.UUID) error {
	title, err := s.q.ProposalTitle(ctx, store.ProposalTitleParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return s.conv.NotifyFollowers(ctx, Subject(s.cp(ctx, p), number), actor, conv.FollowNotice{Kind: string(kind), Excerpt: title, Except: except})
}

// tellFollowers es NotifyFollowers de algo que ya pasó: ni un corte de la petición pierde el aviso ni un fallo del aviso deshace
// lo hecho.
func (s *Service) tellFollowers(ctx context.Context, p store.Project, number int, actor conv.Actor, kind FollowKind, except ...uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), followTimeout)
	defer cancel()
	if err := s.NotifyFollowers(ctx, p, number, actor, kind, except...); err != nil {
		slog.Warn("propuestas: no se pudo avisar a quienes la siguen", "propuesta", number, "tipo", kind, "error", err)
	}
}

// follow deja siguiendo la propuesta a userID por un motivo automático (conv.Reason…). Un silencio se conserva.
func (s *Service) follow(ctx context.Context, p store.Project, number int, userID uuid.UUID, reason string) {
	if err := s.conv.AutoSubscribe(context.WithoutCancel(ctx), Subject(s.cp(ctx, p), number), userID, reason); err != nil {
		slog.Warn("propuestas: no se pudo apuntar a quien la sigue", "propuesta", number, "error", err)
	}
}

// muted dice si userID silenció la propuesta. Ante un fallo se avisa: es peor perder el aviso que repetirlo.
func (s *Service) muted(ctx context.Context, p store.Project, number int, userID uuid.UUID) bool {
	m, err := s.conv.Muted(ctx, Subject(conv.Project{ID: p.ID}, number), userID)
	return err == nil && m
}

// muters son quienes silenciaron la propuesta.
func (s *Service) muters(ctx context.Context, p store.Project, number int) []uuid.UUID {
	ids, err := s.conv.Muters(ctx, Subject(conv.Project{ID: p.ID}, number))
	if err != nil {
		slog.Warn("propuestas: no se pudo leer quién la silenció", "propuesta", number, "error", err)
	}
	return ids
}

// Following es lo que la persona tiene con una propuesta.
type Following struct {
	State string // conv.SubSubscribed | conv.SubMuted | conv.SubMutedAll | "" (no la sigue)
}

// Following dice que la sigue.
func (f Following) Following() bool { return f.State == conv.SubSubscribed }

// Muted dice que la silenció, pero le siguen llegando las menciones y los pedidos de revisión.
func (f Following) Muted() bool { return f.State == conv.SubMuted }

// MutedAll dice que silenció también lo dirigido a ella.
func (f Following) MutedAll() bool { return f.State == conv.SubMutedAll }

// FollowState es lo que userID tiene con la propuesta.
func (s *Service) FollowState(ctx context.Context, p store.Project, number int, userID uuid.UUID) (Following, error) {
	st, err := s.conv.SubscriptionOf(ctx, Subject(s.cp(ctx, p), number), userID)
	return Following{State: st}, err
}

// SetFollow guarda lo que elige la persona: seguir (conv.SubSubscribed), silenciar (conv.SubMuted) o silenciar también las
// menciones y los pedidos de revisión (conv.SubMutedAll).
func (s *Service) SetFollow(ctx context.Context, p store.Project, number int, userID uuid.UUID, state string) error {
	return s.conv.SetSubscription(ctx, Subject(s.cp(ctx, p), number), userID, state)
}

// ClearFollow quita lo que haya elegido: vuelve a lo automático.
func (s *Service) ClearFollow(ctx context.Context, p store.Project, number int, userID uuid.UUID) error {
	_, err := s.conv.ClearSubscription(ctx, Subject(s.cp(ctx, p), number), userID)
	return err
}
