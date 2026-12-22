-- Respuestas guardadas de cada persona (internal/replies).

-- name: ListSavedReplies :many
SELECT id, user_id, title, body, created_at, updated_at FROM saved_replies
WHERE user_id = $1 ORDER BY lower(title), id;

-- name: GetSavedReply :one
SELECT id, user_id, title, body, created_at, updated_at FROM saved_replies WHERE id = $1 AND user_id = $2;

-- Crea la respuesta solo si la persona aún no llegó al tope ($4); sin fila devuelta, el tope se alcanzó.
-- name: CreateSavedReply :one
INSERT INTO saved_replies (user_id, title, body)
SELECT $1, $2, $3 WHERE (SELECT count(*) FROM saved_replies WHERE user_id = $1) < sqlc.arg(max_total)::int
RETURNING id, user_id, title, body, created_at, updated_at;

-- name: UpdateSavedReply :one
UPDATE saved_replies SET title = $3, body = $4, updated_at = now()
WHERE id = $1 AND user_id = $2
RETURNING id, user_id, title, body, created_at, updated_at;

-- name: DeleteSavedReply :execrows
DELETE FROM saved_replies WHERE id = $1 AND user_id = $2;
