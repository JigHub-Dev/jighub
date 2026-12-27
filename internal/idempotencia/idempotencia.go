// Package idempotencia guarda en PostgreSQL las `Idempotency-Key` de la API (tabla `api_idempotency_keys`): quién tiene el envío
// en curso y qué se contestó. La reserva es atómica, así que dos peticiones a la vez con la misma clave no se atienden las dos,
// ni siquiera en procesos distintos. Lo contestado va cifrado con la clave de la instalación: puede llevar secretos.
package idempotencia

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/secretbox"
	"jighub/internal/store"
)

// Kind es una clase de envío: cuánto se recuerda y cuánto puede tener guardado cada cuenta. Pasado el cupo se olvida lo más
// viejo suyo de esa clase.
type Kind struct {
	Name    string
	TTL     time.Duration // desde que se contestó
	Entries int           // también es el tope de envíos en curso
	Bytes   int
}

var (
	// Posts son los POST de la puerta común.
	Posts = Kind{Name: "post", TTL: 10 * time.Minute, Entries: 256, Bytes: 1 << 20}
	// Commits son los envíos de archivos: se recuerdan un día.
	Commits = Kind{Name: "commit", TTL: 24 * time.Hour, Entries: 1024, Bytes: 4 << 20}
)

const (
	// MaxResponse es la respuesta más grande que se guarda: repetida una mayor, se dice que ya se hizo.
	MaxResponse = 128 << 10
	entryCost   = 512 // lo que cuenta en el cupo una entrada aparte de su respuesta
)

// ErrFull: la cuenta ya tiene demasiados envíos en curso.
var ErrFull = errors.New("idempotencia: demasiados envíos en curso") // idioma: no: interno

// Store son las claves guardadas. Master es la clave maestra de la instalación (secretbox).
type Store struct {
	DB     store.DBTX
	Master []byte
}

// Prior es lo que ya había con una clave.
type Prior struct {
	Query []byte
	Body  []byte // huella del cuerpo; nil: la petición en curso todavía lo está leyendo, o terminó sin recibirlo entero
	Done  bool
	// Lost: se hizo, pero su respuesta no se puede devolver (demasiado grande, o cifrada con una clave que ya no está).
	Lost     bool
	Status   int
	Header   http.Header
	Response []byte
}

type saved struct {
	Header http.Header `json:"header,omitempty"`
	Body   []byte      `json:"body,omitempty"`
}

func aad(id string) string { return "idempotencia:" + id }

// Begin reserva id durante lease, o devuelve lo que ya hay. Con prior nil, el envío es de quien llama: lo cierra con Finish o
// lo suelta con Release, dando claim. body puede ser nil si todavía no se leyó.
func (s Store) Begin(ctx context.Context, k Kind, id string, account uuid.UUID, query, body []byte, lease time.Duration) (claim uuid.UUID, prior *Prior, err error) {
	claim = uuid.New()
	for range 2 { // la fila que estorbaba puede soltarse entre una consulta y otra
		rows, err := s.reserve(ctx, account, `INSERT INTO api_idempotency_keys AS k (id, kind, account, claim, query_hash, body_hash, expires_at)
			SELECT $1::text, $2::text, $3::uuid, $4::uuid, $5::bytea, $6::bytea, now() + make_interval(secs => $7::float8)
			WHERE (SELECT count(*) FROM api_idempotency_keys
			       WHERE account = $3::uuid AND kind = $2::text AND status IS NULL AND expires_at > now()) < $8::bigint
			ON CONFLICT (id) DO UPDATE SET kind = excluded.kind, account = excluded.account, claim = excluded.claim,
				query_hash = excluded.query_hash, body_hash = excluded.body_hash, status = NULL, response_sealed = NULL,
				created_at = now(), expires_at = excluded.expires_at
			WHERE k.expires_at <= now()`,
			id, k.Name, account, claim, query, body, lease.Seconds(), k.Entries)
		if err != nil {
			return uuid.Nil, nil, err
		}
		if rows == 1 {
			return claim, nil, nil
		}
		prior, err = s.find(ctx, id)
		if !errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, prior, err
		}
	}
	return uuid.Nil, nil, ErrFull
}

// reserve corre la inserción de una reserva y devuelve cuántas filas puso. Las de una misma cuenta van de una en una: la
// cuenta de envíos en curso y la inserción van tras un cerrojo, así dos a la vez no ocupan el mismo hueco.
func (s Store) reserve(ctx context.Context, account uuid.UUID, insert string, args ...any) (int64, error) {
	pool, ok := s.DB.(interface {
		Begin(context.Context) (pgx.Tx, error)
	})
	if !ok {
		tag, err := s.DB.Exec(ctx, insert, args...)
		return tag.RowsAffected(), err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('jighub:idempotencia:' || current_schema() || ':' || $1::uuid::text, 0))`,
		account); err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx, insert, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}

func (s Store) find(ctx context.Context, id string) (*Prior, error) {
	var p Prior
	var status *int32
	var sealed []byte
	if err := s.DB.QueryRow(ctx, `SELECT query_hash, body_hash, status, response_sealed FROM api_idempotency_keys
		WHERE id = $1 AND expires_at > now()`, id).Scan(&p.Query, &p.Body, &status, &sealed); err != nil {
		return nil, err
	}
	if status == nil {
		return &p, nil
	}
	p.Done, p.Status, p.Lost = true, int(*status), true
	if sealed == nil {
		return &p, nil
	}
	var v saved
	if plain, err := secretbox.Open(s.Master, aad(id), sealed); err == nil && json.Unmarshal(plain, &v) == nil {
		p.Lost, p.Header, p.Response = false, v.Header, v.Body
	}
	return &p, nil
}

// Finish guarda lo que se contestó y deja la cuenta dentro de su cupo.
func (s Store) Finish(ctx context.Context, k Kind, id string, claim uuid.UUID, status int, header http.Header, response, body []byte) error {
	var sealed []byte
	if len(response) <= MaxResponse {
		plain, err := json.Marshal(saved{Header: header, Body: response})
		if err != nil {
			return err
		}
		if sealed, err = secretbox.Seal(s.Master, aad(id), plain); err != nil {
			return err
		}
	}
	var account uuid.UUID
	err := s.DB.QueryRow(ctx, `UPDATE api_idempotency_keys SET status = $3, body_hash = $4, response_sealed = $5,
			expires_at = now() + make_interval(secs => $6::float8)
		WHERE id = $1 AND claim = $2 AND status IS NULL RETURNING account`,
		id, claim, status, body, sealed, k.TTL.Seconds()).Scan(&account)
	if errors.Is(err, pgx.ErrNoRows) { // pasó su plazo y el sitio ya es de otra petición
		return nil
	}
	if err != nil {
		return err
	}
	// Se olvida lo contestado más viejo que no quepa; lo que está en curso cuenta, pero no se toca.
	_, err = s.DB.Exec(ctx, `DELETE FROM api_idempotency_keys WHERE id IN (
		SELECT id FROM (
			SELECT id, status, count(*) OVER w AS n, sum($3::int + coalesce(octet_length(response_sealed), 0)) OVER w AS size
			FROM api_idempotency_keys WHERE account = $1 AND kind = $2 AND expires_at > now()
			WINDOW w AS (ORDER BY (status IS NULL) DESC, (id = $6) DESC, created_at DESC, id ROWS UNBOUNDED PRECEDING)
		) t WHERE status IS NOT NULL AND id <> $6 AND (n > $4::bigint OR size > $5::bigint))`,
		account, k.Name, entryCost, k.Entries, k.Bytes, id)
	return err
}

// Release suelta una reserva sin respuesta: lo que no salió bien se puede repetir con la misma clave. No toca lo terminado.
func (s Store) Release(ctx context.Context, id string, claim uuid.UUID) error {
	_, err := s.DB.Exec(ctx, `DELETE FROM api_idempotency_keys WHERE id = $1 AND claim = $2 AND status IS NULL`, id, claim)
	return err
}

// Purge borra lo caducado y devuelve cuánto era (internal/jobs).
func Purge(ctx context.Context, db store.DBTX) (int64, error) {
	tag, err := db.Exec(ctx, `DELETE FROM api_idempotency_keys WHERE expires_at <= now()`)
	return tag.RowsAffected(), err
}
