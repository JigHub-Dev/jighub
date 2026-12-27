package estado

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/secret"
)

// Seguir el estado del servicio por correo. Una dirección solo queda apuntada cuando alguien abre el enlace que le llegó y lo
// confirma; la petición no mira si ya estaba apuntada, así que contesta igual exista o no. Aquí están los datos: la web recibe
// las peticiones y internal/notify manda los correos.

// Las páginas que abren los enlaces de los correos. Se ven sin entrar y las autoriza el token.
const (
	ConfirmPath     = "/estado-del-servicio/correo/confirmar"
	UnsubscribePath = "/estado-del-servicio/correo/baja"
)

const (
	// MaxSubscribers es el tope de direcciones apuntadas.
	MaxSubscribers = 2000
	// RequestTTL es lo que vive una petición sin confirmar. Mientras vive, la misma dirección no recibe otra confirmación.
	RequestTTL = 24 * time.Hour
	// newsDays son los días que una novedad espera a salir: después queda solo en la página.
	newsDays = 3
)

var (
	// ErrBadLink es un enlace de confirmación caducado, usado o inventado.
	ErrBadLink = errors.New("estado: el enlace de confirmación no vale") // idioma: no
	// ErrListFull es la lista en su tope.
	ErrListFull = errors.New("estado: la lista de avisos por correo está llena") // idioma: no
)

// DB es lo que piden estas funciones: el pool o una transacción.
type DB interface {
	Begin(ctx context.Context) (pgx.Tx, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Request deja una petición sin confirmar y borra las caducadas. Si la dirección ya tiene una viva no hace nada.
func Request(ctx context.Context, db DB, email string) error {
	if _, err := db.Exec(ctx, `DELETE FROM status_subscription_requests WHERE expires_at <= now()`); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `INSERT INTO status_subscription_requests (email, expires_at) VALUES ($1, now() + make_interval(secs => $2))
		ON CONFLICT (email) DO NOTHING`, email, RequestTTL.Seconds())
	return err
}

// ValidLink dice si un enlace de confirmación sigue valiendo, sin gastarlo.
func ValidLink(ctx context.Context, db DB, token string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM status_subscription_requests WHERE token_hash = $1 AND expires_at > now())`,
		secret.Hash(token)).Scan(&ok)
	return ok, err
}

// Confirm gasta el enlace y apunta la dirección.
func Confirm(ctx context.Context, db DB, token string) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var email string
		err := tx.QueryRow(ctx, `DELETE FROM status_subscription_requests WHERE token_hash = $1 AND expires_at > now() RETURNING email`,
			secret.Hash(token)).Scan(&email)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrBadLink
		case err != nil:
			return err
		}
		n, err := Followers(ctx, tx)
		if err != nil {
			return err
		}
		if n >= MaxSubscribers {
			return ErrListFull
		}
		_, err = tx.Exec(ctx, `INSERT INTO status_subscribers (email) VALUES ($1) ON CONFLICT (email) DO NOTHING`, email)
		return err
	})
}

// Followers es cuántas direcciones están apuntadas. La lista no se enseña a nadie.
func Followers(ctx context.Context, db DB) (n int, err error) {
	err = db.QueryRow(ctx, `SELECT count(*) FROM status_subscribers`).Scan(&n)
	return n, err
}

// Unsubscribe borra la dirección y lo que tenía pendiente. Repetirlo no falla.
func Unsubscribe(ctx context.Context, db DB, id uuid.UUID) error {
	_, err := db.Exec(ctx, `DELETE FROM status_subscribers WHERE id = $1`, id)
	return err
}

func unsubscribeMAC(key []byte, id uuid.UUID) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("jighub:estado-baja:v1"))
	mac.Write(id[:])
	return mac.Sum(nil)
}

// UnsubscribeToken firma la baja de una dirección apuntada. No caduca y solo sirve para borrarla.
func UnsubscribeToken(key []byte, id uuid.UUID) string {
	return id.String() + "." + base64.RawURLEncoding.EncodeToString(unsubscribeMAC(key, id))
}

// ParseUnsubscribeToken comprueba la firma y devuelve de quién es el enlace.
func ParseUnsubscribeToken(key []byte, token string) (uuid.UUID, bool) {
	head, tail, ok := strings.Cut(token, ".")
	if !ok || len(key) == 0 || len(token) > 100 {
		return uuid.Nil, false
	}
	id, err1 := uuid.Parse(head)
	mac, err2 := base64.RawURLEncoding.DecodeString(tail)
	if err1 != nil || err2 != nil || !hmac.Equal(mac, unsubscribeMAC(key, id)) {
		return uuid.Nil, false
	}
	return id, true
}

// Enqueue deja para cada dirección apuntada el último texto de un incidente. Va en la transacción que lo publica.
func Enqueue(ctx context.Context, tx pgx.Tx, incident uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO status_mail_queue (subscriber_id, update_id)
		SELECT s.id, u.id FROM status_subscribers s,
			(SELECT id FROM service_incident_updates WHERE incident_id = $1 ORDER BY id DESC LIMIT 1) u
		ON CONFLICT DO NOTHING`, incident)
	return err
}

// Prune borra las peticiones caducadas y las novedades viejas. retired: quien administra retiró la página, y entonces no sale
// nada (lo pendiente se descarta). Sin ajuste, solo puede haber direcciones apuntadas donde la página nace publicada.
func Prune(ctx context.Context, db DB) (retired bool, err error) {
	if _, err = db.Exec(ctx, `DELETE FROM status_subscription_requests WHERE expires_at <= now()`); err != nil {
		return false, err
	}
	if err = db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM instance_settings WHERE key = $1 AND value = 'false')`, SettingPublic).Scan(&retired); err != nil {
		return false, err
	}
	_, err = db.Exec(ctx, `DELETE FROM status_mail_queue q USING service_incident_updates u
		WHERE u.id = q.update_id AND ($1 OR u.created_at < now() - make_interval(days => $2))`, retired, newsDays)
	return retired, err
}

// Unsent son las direcciones que esperan su correo de confirmación.
func Unsent(ctx context.Context, db DB, limit int) ([]string, error) {
	rows, err := db.Query(ctx, `SELECT email FROM status_subscription_requests
		WHERE sent_at IS NULL AND expires_at > now() ORDER BY expires_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Subscribed dice si una dirección ya está apuntada. Solo lo mira el envío, nunca una petición de la web.
func Subscribed(ctx context.Context, db DB, email string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM status_subscribers WHERE email = $1)`, email).Scan(&ok)
	return ok, err
}

// DropRequest olvida una petición sin confirmar.
func DropRequest(ctx context.Context, db DB, email string) error {
	_, err := db.Exec(ctx, `DELETE FROM status_subscription_requests WHERE email = $1`, email)
	return err
}

// SetLink guarda el SHA-256 del enlace que va a salir.
func SetLink(ctx context.Context, db DB, email, token string) error {
	_, err := db.Exec(ctx, `UPDATE status_subscription_requests SET token_hash = $2 WHERE email = $1`, email, secret.Hash(token))
	return err
}

// MarkSent anota que la confirmación salió: no se manda otra mientras la petición viva.
func MarkSent(ctx context.Context, db DB, email string) error {
	_, err := db.Exec(ctx, `UPDATE status_subscription_requests SET sent_at = now() WHERE email = $1`, email)
	return err
}

// News es una novedad pendiente de salir hacia una dirección.
type News struct {
	Subscriber uuid.UUID
	Email      string
	UpdateID   int64
	Incident   uuid.UUID
	Title      string
	Part       string
	Closed     bool
	Body       string
	At         time.Time
}

// PendingNews son las novedades sin salir, juntas las de cada dirección y en el orden en que se publicaron.
func PendingNews(ctx context.Context, db DB, limit int) ([]News, error) {
	rows, err := db.Query(ctx, `SELECT s.id, s.email, u.id, i.id, i.title, i.part, i.closed_at IS NOT NULL, u.body, u.created_at
		FROM status_mail_queue q
		JOIN status_subscribers s ON s.id = q.subscriber_id
		JOIN service_incident_updates u ON u.id = q.update_id
		JOIN service_incidents i ON i.id = u.incident_id
		ORDER BY q.subscriber_id, u.id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[News])
}

// Delivered quita de la cola lo que ya salió (o no se va a volver a intentar).
func Delivered(ctx context.Context, db DB, subscriber uuid.UUID, updates []int64) error {
	_, err := db.Exec(ctx, `DELETE FROM status_mail_queue WHERE subscriber_id = $1 AND update_id = ANY($2)`, subscriber, updates)
	return err
}
