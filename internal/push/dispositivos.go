// Package push son los avisos en el teléfono (docs/diseno/telefono.md): los dispositivos de cada persona, el reparto de lo
// pendiente y el protocolo Web Push (RFC 8030, 8291 y 8292) con la biblioteca estándar.
package push

import (
	"context"
	"crypto/hmac"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/store"
)

const maxDevices = 10

var (
	// ErrLimit: la cuenta ya tiene todos los dispositivos que admite.
	ErrLimit = errors.New("push: demasiados dispositivos")
	// ErrUnknown: pide el reatado automático y la cuenta no tiene ese dispositivo.
	ErrUnknown = errors.New("push: no hay dispositivo que volver a atar") // idioma: no (la web pone su propio texto)
	// ErrNotFound: no hay tal dispositivo en la cuenta.
	ErrNotFound = errors.New("push: no existe ese dispositivo") // idioma: no (la web pone su propio texto)
)

// Service junta los dispositivos y el envío. Todo lo que pide la web lleva la cuenta: cada quien toca solo lo suyo.
type Service struct {
	pool *pgxpool.Pool
	q    store.Querier
	key  *Key

	// Sender entrega; por omisión, Web Push.
	Sender Sender
	// Cloud: instalación de varios clientes, donde una sesión de SSO nunca abre la cuenta entera.
	Cloud bool
	// Subject nombra el asunto de una conversación y da su ruta dentro del proyecto, como para el correo.
	Subject func(ctx context.Context, kind, key string) (ref, path string)
	// Now y Margin los cambian las pruebas.
	Now    func() time.Time
	Margin time.Duration
}

// New arma el servicio con la parte privada de la clave VAPID (Derive). baseURL es quién envía, para los servicios de avisos.
func New(pool *pgxpool.Pool, q store.Querier, vapid []byte, baseURL string) (*Service, error) {
	key, err := parseKey(vapid)
	if err != nil {
		return nil, err
	}
	subject := baseURL
	if !strings.HasPrefix(subject, "https://") { // desarrollo en local
		subject = "mailto:jighub@localhost"
	}
	return &Service{pool: pool, q: q, key: key, Sender: newClient(key, subject), Now: time.Now, Margin: margin}, nil
}

// PublicKey es la clave VAPID que necesita el navegador para suscribirse.
func (s *Service) PublicKey() string { return s.key.Public() }

// Registration es lo que manda el navegador al apuntarse.
type Registration struct {
	Endpoint, P256dh, Auth string
	TZ, Name               string
	// Reattach: lo pide jighub solo, al volver a entrar o al cambiar la suscripción, no la persona con el botón.
	Reattach bool
	// Previous es la dirección que la nueva sustituye, si el navegador la cambió.
	Previous string
}

// Register apunta un navegador o, si la cuenta ya lo tenía, lo ata a la sesión de ahora sin cambiar sus preferencias. Lo
// automático (Reattach) nunca crea un dispositivo: solo sigue a uno de esta cuenta, por su dirección o por la anterior.
func (s *Service) Register(ctx context.Context, user uuid.UUID, session []byte, r Registration) error {
	sub, err := ParseSubscription(r.Endpoint, r.P256dh, r.Auth)
	if err != nil {
		return err
	}
	name, tz := cleanName(r.Name), cleanTZ(r.TZ)
	return s.locked(ctx, user, func(q *store.Queries) error {
		rebind := func(device uuid.UUID) error {
			return q.RebindPushDevice(ctx, store.RebindPushDeviceParams{ID: device, UserID: user, SessionTokenHash: session,
				Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth, Name: name, Tz: tz})
		}
		cur, err := q.GetPushDeviceByEndpoint(ctx, sub.Endpoint)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		known := err == nil
		if known && cur.UserID == user {
			return rebind(cur.ID)
		}
		if r.Reattach {
			if _, err := checkEndpoint(r.Previous); known || err != nil {
				return ErrUnknown
			}
			old, err := q.GetPushDeviceByEndpoint(ctx, r.Previous)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				return ErrUnknown
			case err != nil:
				return err
			case old.UserID != user:
				return ErrUnknown
			}
			return rebind(old.ID)
		}
		if known {
			// El mismo navegador con otra cuenta. Solo quien tiene sus claves (no basta con saber la dirección) lo cambia de dueño.
			if !hmac.Equal(cur.P256dh, sub.P256dh) || !hmac.Equal(cur.Auth, sub.Auth) {
				return ErrDevice
			}
			if err := q.DropPushDevice(ctx, store.DropPushDeviceParams{ID: cur.ID, Endpoint: cur.Endpoint}); err != nil {
				return err
			}
		}
		n, err := q.CountPushDevices(ctx, user)
		if err != nil {
			return err
		}
		if n >= maxDevices {
			evicted, err := q.EvictPushDevice(ctx, user)
			if err != nil {
				return err
			}
			if evicted == 0 {
				return ErrLimit
			}
		}
		return q.InsertPushDevice(ctx, store.InsertPushDeviceParams{UserID: user, SessionTokenHash: session,
			Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth, Name: name, Tz: tz})
	})
}

// Devices son los dispositivos de la cuenta, reciban o no.
func (s *Service) Devices(ctx context.Context, user uuid.UUID) ([]store.ListPushDevicesRow, error) {
	return s.q.ListPushDevices(ctx, user)
}

// Remove quita un dispositivo de la cuenta.
func (s *Service) Remove(ctx context.Context, user, device uuid.UUID) error {
	n, err := s.q.RemovePushDevice(ctx, store.RemovePushDeviceParams{ID: device, UserID: user})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Prefs es lo que se elige por dispositivo. QuietFrom y QuietTo son minutos desde las 00:00 en su zona, o nil los dos.
type Prefs struct {
	Broken, Review, Mentions                  bool
	Questions, AgentStuck, SwarmStall, Limits bool
	AgentIdle, QueueDrained                   bool
	ShowText                                  bool
	QuietFrom, QuietTo                        *int16
}

// Update cambia las preferencias de un dispositivo de la cuenta.
func (s *Service) Update(ctx context.Context, user, device uuid.UUID, p Prefs) error {
	n, err := s.q.UpdatePushDevice(ctx, store.UpdatePushDeviceParams{ID: device, UserID: user, Broken: p.Broken, Review: p.Review,
		Mentions: p.Mentions, Questions: p.Questions, AgentStuck: p.AgentStuck, SwarmStall: p.SwarmStall, Limits: p.Limits,
		AgentIdle: p.AgentIdle, QueueDrained: p.QueueDrained,
		ShowText: p.ShowText, QuietFrom: p.QuietFrom, QuietTo: p.QuietTo})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// locked corre fn en una transacción con el cerrojo de la cuenta: el tope se cuenta y se cumple sin carreras.
func (s *Service) locked(ctx context.Context, user uuid.UUID, fn func(*store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if err := q.LockPushUser(ctx, user.String()); err != nil {
		return err
	}
	if err := fn(q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// cleanName deja el nombre del navegador sin caracteres de control y corto.
func cleanName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, "")))
	if runes := []rune(name); len(runes) > 60 {
		name = string(runes[:60])
	}
	if name == "" {
		return "Navegador"
	}
	return name
}

// cleanTZ da la zona horaria del navegador si se conoce; si no, UTC.
func cleanTZ(tz string) string {
	if tz == "" || tz == "Local" || len(tz) > 64 {
		return "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return "UTC"
	}
	return tz
}
