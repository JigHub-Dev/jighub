-- name: LockTextLimit :exec
-- Hasta el fin de la transacción: dos escrituras a la vez no se saltan un tope de la misma cuenta.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:texto:' || current_schema() || ':' || sqlc.arg(subject)::uuid::text, 0));

-- name: PruneTextWrites :exec
DELETE FROM text_writes WHERE account = sqlc.arg(account) AND created_at < sqlc.arg(before);

-- name: ListTextWrites :many
SELECT kind, bytes, created_at FROM text_writes WHERE account = sqlc.arg(account) AND created_at > sqlc.arg(since) ORDER BY created_at;

-- name: AddTextWrite :exec
INSERT INTO text_writes (account, kind, bytes, created_at) VALUES (sqlc.arg(account), sqlc.arg(kind), sqlc.arg(bytes), sqlc.arg(created_at));

-- name: AddProjectText :one
-- La fila queda bloqueada hasta el fin de la transacción: quien se pasa del tope la deshace.
INSERT INTO project_text AS t (project_id, bytes, outside_bytes) VALUES (sqlc.arg(project_id), sqlc.arg(bytes), sqlc.arg(outside_bytes))
ON CONFLICT (project_id) DO UPDATE SET bytes = t.bytes + excluded.bytes, outside_bytes = t.outside_bytes + excluded.outside_bytes
RETURNING bytes, outside_bytes;

-- name: SubProjectText :exec
-- Al borrar un texto. Nunca baja de cero: lo anterior al tope no se sumó.
UPDATE project_text SET bytes = GREATEST(bytes - sqlc.arg(bytes), 0), outside_bytes = GREATEST(outside_bytes - sqlc.arg(outside_bytes), 0)
WHERE project_id = sqlc.arg(project_id);
