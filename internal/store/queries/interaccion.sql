-- Interacción de issues (migración 20261222180000_interaccion_issues.sql): suscripciones de la conversación y fijados.

-- ---- suscripciones ----

-- Suscribe por un motivo automático (abrir, comentar, asignar, mencionar). No toca una fila que ya exista: un silencio
-- o una suscripción manual ganan siempre.
-- name: AutoSubscribe :exec
INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
VALUES ($1, $2, $3, $4, 'subscribed', $5)
ON CONFLICT DO NOTHING;

-- Lo que la persona elige a mano: suscribirse o silenciar.
-- name: SetSubjectSubscription :exec
INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
VALUES ($1, $2, $3, $4, $5, 'manual')
ON CONFLICT (project_id, subject_kind, subject_key, user_id)
DO UPDATE SET state = EXCLUDED.state, reason = 'manual', updated_at = now();

-- name: ClearSubjectSubscription :execrows
DELETE FROM conv_subscriptions WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND user_id = $4;

-- name: GetSubjectSubscription :one
SELECT state FROM conv_subscriptions WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND user_id = $4;

-- name: SubjectSubscribers :many
SELECT user_id FROM conv_subscriptions
WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND state = 'subscribed'
ORDER BY created_at, user_id;

-- Quién abrió el sujeto y sigue suscrito: le llega la respuesta aunque no sea dentro de un hilo suyo.
-- name: SubjectAuthors :many
SELECT user_id FROM conv_subscriptions
WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND state = 'subscribed' AND reason = 'author';

-- name: IsSubjectMuted :one
SELECT EXISTS (SELECT 1 FROM conv_subscriptions
               WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND user_id = $4 AND state IN ('muted', 'muted_all'));

-- ---- fijados ----

-- name: PinIssue :execrows
UPDATE issues SET pinned_at = now() WHERE project_id = $1 AND number = $2 AND state = 'open' AND pinned_at IS NULL;

-- name: UnpinIssue :execrows
UPDATE issues SET pinned_at = NULL WHERE project_id = $1 AND number = $2 AND pinned_at IS NOT NULL;

-- name: CountPinnedIssues :one
SELECT count(*)::integer FROM issues WHERE project_id = $1 AND pinned_at IS NOT NULL;

-- ---- reacciones (cuentas de un solo comentario, para la API) ----

-- name: CountReactionsOf :many
SELECT emoji, count(*)::integer AS n FROM conv_reactions WHERE comment_id = $1 GROUP BY emoji;
