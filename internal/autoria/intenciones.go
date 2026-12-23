package autoria

// Avisos de intención: un agente dice «voy a tocar esta ruta» y los demás lo ven antes de empezar
// (docs/diseno/QUIEN-ESTA-EN-UNA-RUTA.md). Es una reserva blanda: no bloquea, no da permisos y caduca sola. Quien llama ya
// comprobó los permisos (avisar, quien entra cambios; verlos, los miembros) y ctx lleva la organización del proyecto.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// Cuánto dura un aviso: lo que se pida, entre el mínimo y el máximo.
	IntentDefault = time.Hour
	IntentMin     = 5 * time.Minute
	IntentMax     = 4 * time.Hour
	// Avisos vivos a la vez. Son topes contra un agente desbocado, no cupos exactos: dos avisos a la vez pueden pasarse en uno.
	MaxIntentsPerAccount = 20
	MaxIntentsPerProject = 200
	// MaxIntentsShown son los que se nombran en una ruta.
	MaxIntentsShown = 20
	// MaxIntentsListed son los que se dan al mirar el proyecto entero.
	MaxIntentsListed = 100
)

// ErrIntentLimit: no caben más avisos vivos.
var ErrIntentLimit = errors.New("hay demasiados avisos vivos (20 por cuenta y 200 por proyecto): retira alguno o espera a que venzan")

// Intent es un aviso vivo. Account es el nombre de la cuenta que lo puso: no siempre es el del agente.
type Intent struct {
	Agent, Account, Path, Note string
	CreatedAt, ExpiresAt       time.Time
}

type intentDB interface {
	querier
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// El que se renueva no cuenta para los topes.
const declareIntentSQL = `WITH live AS (
  SELECT count(*) FILTER (WHERE user_id = $2) AS by_account, count(*) AS total FROM path_intents
  WHERE project_id = $1 AND expires_at > $6 AND NOT (user_id = $2 AND lower(agent) = lower($3::text) AND path = $4::text))
INSERT INTO path_intents (project_id, user_id, agent, path, note, created_at, expires_at)
SELECT $1, $2, $3::text, $4::text, $5::text, $6, $7 FROM live WHERE by_account < $8::int AND total < $9::int
ON CONFLICT (project_id, user_id, lower(agent), md5(path))
DO UPDATE SET agent = EXCLUDED.agent, note = EXCLUDED.note, expires_at = EXCLUDED.expires_at
RETURNING created_at`

// DeclareIntent apunta o renueva el aviso de in (Agent, Path y Note) a nombre de la cuenta user, por ttl desde now.
func DeclareIntent(ctx context.Context, db intentDB, project, user uuid.UUID, in Intent, ttl time.Duration, now time.Time) (Intent, error) {
	// Los vencidos se van aquí: no hace falta una pasada de fondo para algo que dura horas.
	if _, err := db.Exec(ctx, `DELETE FROM path_intents WHERE project_id = $1 AND expires_at <= $2`, project, now); err != nil {
		return Intent{}, err
	}
	in.ExpiresAt = now.Add(ttl)
	err := db.QueryRow(ctx, declareIntentSQL, project, user, in.Agent, in.Path, in.Note, now, in.ExpiresAt,
		MaxIntentsPerAccount, MaxIntentsPerProject).Scan(&in.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Intent{}, ErrIntentLimit
	}
	return in, err
}

// WithdrawIntent quita el aviso propio en esa ruta. No haberlo no es un error.
func WithdrawIntent(ctx context.Context, db intentDB, project, user uuid.UUID, agent, path string) error {
	_, err := db.Exec(ctx, `DELETE FROM path_intents WHERE project_id = $1 AND user_id = $2 AND lower(agent) = lower($3::text) AND path = $4::text`,
		project, user, agent, path)
	return err
}

// Toca una ruta el aviso sobre ella, sobre algo de dentro o sobre una carpeta que la contiene.
const intentsOnSQL = `SELECT x.agent, u.handle::text, x.path, x.note, x.created_at, x.expires_at
FROM path_intents x JOIN users u ON u.id = x.user_id AND u.disabled_at IS NULL
WHERE x.project_id = $1 AND x.expires_at > $2
  AND EXISTS (SELECT 1 FROM unnest($3::text[]) AS r(rel)
    WHERE x.path = r.rel OR starts_with(x.path, r.rel || '/') OR starts_with(r.rel, x.path || '/'))
ORDER BY x.created_at, x.agent LIMIT $4`

const liveIntentsSQL = `SELECT x.agent, u.handle::text, x.path, x.note, x.created_at, x.expires_at
FROM path_intents x JOIN users u ON u.id = x.user_id AND u.disabled_at IS NULL
WHERE x.project_id = $1 AND x.expires_at > $2
ORDER BY x.created_at, x.agent LIMIT $3`

// LiveIntents son los avisos vivos de todo el proyecto, el más antiguo primero, hasta MaxIntentsListed.
func LiveIntents(ctx context.Context, db intentDB, project uuid.UUID, now time.Time) ([]Intent, error) {
	rows, err := db.Query(ctx, liveIntentsSQL, project, now, MaxIntentsListed)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanIntent)
}

func scanIntent(row pgx.CollectableRow) (Intent, error) {
	var i Intent
	err := row.Scan(&i.Agent, &i.Account, &i.Path, &i.Note, &i.CreatedAt, &i.ExpiresAt)
	return i, err
}

// IntentsOn son los avisos vivos que tocan alguna de rels, el más antiguo primero (llegó antes), hasta MaxIntentsShown.
func IntentsOn(ctx context.Context, db intentDB, project uuid.UUID, now time.Time, rels ...string) ([]Intent, error) {
	rows, err := db.Query(ctx, intentsOnSQL, project, now, rels, MaxIntentsShown)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanIntent)
}
