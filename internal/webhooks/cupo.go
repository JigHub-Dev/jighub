package webhooks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Cupo de pruebas y reenvíos, juntos, por minuto (web y API). Es por proceso.
const (
	MaxManualPerMinute    = 10 // por webhook
	MaxManualPerOrgMinute = 30 // por organización
)

// Tope de entregas pendientes: lo que se emite por encima queda anotado como fallido y no entra en la cola.
const (
	MaxPendingPerHook = 500
	MaxPendingPerOrg  = 1000
)

const queueFull = "cola llena: hay demasiadas entregas pendientes de este webhook o de su organización"

// ErrQueueFull dice que no cabe otra prueba o reenvío: saldría anotado como fallido sin llegar a mandarse.
var ErrQueueFull = fmt.Errorf("la cola de entregas está llena (admite %d pendientes por webhook y %d por organización): espera un minuto a que salgan y vuelve a intentarlo",
	MaxPendingPerHook, MaxPendingPerOrg)

// room comprueba que cabe otra entrega pedida a mano, antes de gastar cupo.
func (s *Service) room(ctx context.Context, hook uuid.UUID) error {
	n, err := s.q.CountPendingDeliveries(ctx, hook)
	if err != nil {
		return err
	}
	if int(n.OfHook) >= MaxPendingPerHook || int(n.OfOrg) >= MaxPendingPerOrg {
		return ErrQueueFull
	}
	return nil
}

// ErrTooMany dice que se gastó el cupo de pruebas y reenvíos del minuto.
var ErrTooMany = fmt.Errorf("se llegó al cupo de pruebas y reenvíos (%d por minuto en cada webhook y %d en la organización); espera un minuto y vuelve a intentarlo",
	MaxManualPerMinute, MaxManualPerOrgMinute)

// manualQuota recuerda cuándo se pidió cada prueba o reenvío del último minuto. El valor cero sirve.
type manualQuota struct {
	mu   sync.Mutex
	seen map[uuid.UUID][]time.Time // por webhook y por organización
}

func (m *manualQuota) take(org, hook uuid.UUID, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen == nil {
		m.seen = map[uuid.UUID][]time.Time{}
	}
	from := now.Add(-time.Minute)
	if len(m.seen) > 1000 { // no crece sin fin: se suelta lo que no tiene nada reciente
		for k, v := range m.seen {
			if len(v) == 0 || !v[len(v)-1].After(from) {
				delete(m.seen, k)
			}
		}
	}
	recent := func(k uuid.UUID) []time.Time {
		out := m.seen[k][:0]
		for _, at := range m.seen[k] {
			if at.After(from) {
				out = append(out, at)
			}
		}
		m.seen[k] = out
		return out
	}
	h, o := recent(hook), recent(org)
	if len(h) >= MaxManualPerMinute || len(o) >= MaxManualPerOrgMinute {
		return false
	}
	m.seen[hook], m.seen[org] = append(h, now), append(o, now)
	return true
}

// Turn es lo que la cola necesita saber de una entrega para darle turno.
type Turn struct {
	Owner, Org, Hook uuid.UUID
	// Host es el destino, para repartir turnos y ritmo entre quienes entregan al mismo.
	Host string
	// Sends es falso si se cierra sin llamar al destino (webhook pausado, ya entregada): no necesita turno.
	Sends bool
}

// HostPace es cuántas entregas por minuto admite un destino; 0, sin tope.
func (s *Service) HostPace() int { return s.perHost }

// overDay cuenta un intento contra el tope diario del dueño de la organización del webhook. Vacío: cabe; si no, lo que se
// anota en la entrega.
func (s *Service) overDay(ctx context.Context, hook uuid.UUID) (string, error) {
	if s.perOwnerDay <= 0 {
		return "", nil
	}
	p, err := s.q.WebhookPayer(ctx, hook)
	if err != nil {
		return "", err
	}
	row, err := s.q.HitThrottle(ctx, store.HitThrottleParams{Key: "webhook-dia:" + p.Payer.String(), WindowSeconds: (24 * time.Hour).Seconds()})
	if err != nil || int(row.Hits) <= s.perOwnerDay {
		return "", err
	}
	again := row.WindowStart.Time.Add(24 * time.Hour).UTC().Format("2006-01-02 15:04")
	return fmt.Sprintf("se llegó al tope de %d entregas al día: se puede reenviar a partir del %s (UTC)", s.perOwnerDay, again), nil
}

// TurnOf dice de quién es una entrega. found es falso si la entrega o su webhook ya no existen: no queda nada que hacer.
func (s *Service) TurnOf(ctx context.Context, delivery uuid.UUID) (t Turn, found bool, err error) {
	d, err := s.q.GetDelivery(ctx, delivery)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, false, nil
	} else if err != nil {
		return t, false, err
	}
	w, err := s.q.GetWebhook(ctx, d.WebhookID)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, false, nil
	} else if err != nil {
		return t, false, err
	}
	p, err := s.q.WebhookPayer(ctx, w.ID)
	if err != nil {
		return t, false, err
	}
	paused := d.RedeliveryOf == nil && d.EventType != Ping && (!w.Active || w.PausedAt.Valid)
	host := ""
	if u, err := url.Parse(s.opened(w).Url); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	return Turn{Owner: p.Payer, Org: p.OrgID, Hook: w.ID, Host: host, Sends: d.State != "delivered" && !paused}, true, nil
}

// enqueue manda a la cola una entrega ya guardada, salvo que su webhook o su organización tengan la cola llena. Cuanto más
// tiene pendiente la organización, menor es la prioridad: su atraso no va delante de lo de los demás.
func (s *Service) enqueue(ctx context.Context, hook, delivery uuid.UUID) {
	priority := 1
	n, err := s.q.CountPendingDeliveries(ctx, hook)
	switch {
	case err != nil:
		slog.Warn("webhooks: no se pudo contar la cola", "entrega", delivery, "error", err)
	case int(n.OfHook) > MaxPendingPerHook || int(n.OfOrg) > MaxPendingPerOrg: // los dos cuentan la que se acaba de guardar
		if err := s.q.FailDelivery(ctx, store.FailDeliveryParams{ID: delivery, Error: queueFull}); err != nil {
			slog.Warn("webhooks: no se pudo anotar la cola llena", "entrega", delivery, "error", err)
		}
		slog.Warn("webhooks: cola llena, la entrega no sale", "webhook", hook, "entrega", delivery, "pendientes_webhook", n.OfHook, "pendientes_organizacion", n.OfOrg)
		return
	case n.OfOrg > 500:
		priority = 4
	case n.OfOrg > 100:
		priority = 3
	case n.OfOrg > 10:
		priority = 2
	}
	s.dispatch(ctx, delivery, priority)
}
