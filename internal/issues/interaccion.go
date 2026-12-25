package issues

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Interacción de un issue: fijarlo arriba de la lista del proyecto y suscribirse o silenciarlo. Guía: docs/ISSUES.md,
// «Interacción».

// MaxPinned es cuántos issues puede tener fijados un proyecto.
const MaxPinned = 3

// ErrPinLimit es el error de fijar uno más del tope.
var ErrPinLimit = errors.New("el proyecto ya tiene 3 issues fijados: desfija uno antes de fijar otro")

// Pin fija un issue abierto arriba de la lista (hasta MaxPinned por proyecto). Fijar uno ya fijado no hace nada. Un issue
// cerrado no se fija (ErrState); cerrarlo lo desfija. Quien llama comprueba `project.land`.
func (s *Service) Pin(ctx context.Context, p conv.Project, number int, actor conv.Actor) error {
	changed := false
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		// El tope se comprueba y se aplica bajo un cierre por proyecto: dos fijados a la vez no pueden pasarse de tres.
		if err := q.LockIssueRelations(ctx, "pins:"+p.ID.String()); err != nil {
			return err
		}
		i, err := q.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: int32(number)})
		if isNoRows(err) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if i.State != "open" {
			return ErrState
		}
		if i.PinnedAt.Valid {
			return nil
		}
		n, err := q.CountPinnedIssues(ctx, p.ID)
		if err != nil {
			return err
		}
		if int(n) >= MaxPinned {
			return ErrPinLimit
		}
		rows, err := q.PinIssue(ctx, store.PinIssueParams{ProjectID: p.ID, Number: int32(number)})
		changed = rows > 0
		return err
	})
	if err != nil || !changed {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "pinned", nil)
}

// Unpin quita el fijado. Desfijar uno que no está fijado no hace nada.
func (s *Service) Unpin(ctx context.Context, p conv.Project, number int, actor conv.Actor) error {
	if _, err := s.Get(ctx, p, number); err != nil {
		return err
	}
	n, err := s.q.UnpinIssue(ctx, store.UnpinIssueParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil || n == 0 {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "unpinned", nil)
}

// Pinned devuelve los issues fijados del proyecto, el más reciente primero.
func (s *Service) Pinned(ctx context.Context, p conv.Project) ([]Issue, error) {
	return s.All(ctx, p, Query{Pinned: true}, MaxPinned)
}

// Subscription es el estado de una persona frente a un issue.
type Subscription struct {
	State string // conv.SubSubscribed | conv.SubMuted | "" (sin fila: no sigue el issue)
	// EveryComment dice que, además de seguirlo, pidió cada comentario nuevo.
	EveryComment bool
}

// SubAll es cómo dicen la API, MCP y jh «lo sigo y avísame de cada comentario».
const SubAll = "all"

// Level es el estado con «cada comentario» a la vista: SubAll, conv.SubSubscribed, conv.SubMuted o "".
func (s Subscription) Level() string {
	if s.EveryComment {
		return SubAll
	}
	return s.State
}

// Subscribed dice que recibe avisos de lo que pasa en el issue.
func (s Subscription) Subscribed() bool { return s.State == conv.SubSubscribed }

// Muted dice que lo silenció.
func (s Subscription) Muted() bool { return s.State == conv.SubMuted }

// SubscriptionOf devuelve si la persona sigue el issue, lo silenció o no tiene nada.
func (s *Service) SubscriptionOf(ctx context.Context, p conv.Project, number int, userID uuid.UUID) (Subscription, error) {
	st, err := s.conv.SubscriptionOf(ctx, Subject(p, number), userID)
	sub := Subscription{State: st}
	if err == nil && st == conv.SubSubscribed {
		sub.EveryComment, err = s.conv.EveryComment(ctx, Subject(p, number), userID)
	}
	return sub, err
}

// SubscribeAll suscribe a la persona y le avisa además de cada comentario nuevo del issue.
func (s *Service) SubscribeAll(ctx context.Context, p conv.Project, number int, userID uuid.UUID) error {
	if _, err := s.Get(ctx, p, number); err != nil {
		return err
	}
	return s.conv.SetEveryComment(ctx, Subject(p, number), userID)
}

// Subscribe suscribe a la persona a los avisos del issue (también si lo había silenciado).
func (s *Service) Subscribe(ctx context.Context, p conv.Project, number int, userID uuid.UUID) error {
	if _, err := s.Get(ctx, p, number); err != nil {
		return err
	}
	return s.conv.SetSubscription(ctx, Subject(p, number), userID, conv.SubSubscribed)
}

// Mute silencia el issue: la persona deja de recibir sus avisos, salvo ser asignada y las menciones directas.
func (s *Service) Mute(ctx context.Context, p conv.Project, number int, userID uuid.UUID) error {
	if _, err := s.Get(ctx, p, number); err != nil {
		return err
	}
	return s.conv.SetSubscription(ctx, Subject(p, number), userID, conv.SubMuted)
}

// Unsubscribe quita la suscripción o el silencio de la persona (vuelve a lo automático: se suscribe de nuevo si comenta, la
// asignan o la mencionan). Devuelve si había algo que quitar.
func (s *Service) Unsubscribe(ctx context.Context, p conv.Project, number int, userID uuid.UUID) (bool, error) {
	if _, err := s.Get(ctx, p, number); err != nil {
		return false, err
	}
	return s.conv.ClearSubscription(ctx, Subject(p, number), userID)
}
