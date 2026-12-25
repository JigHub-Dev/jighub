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
INSERT INTO project_text AS t (project_id, bytes, outside_bytes, outside_by) VALUES (sqlc.arg(project_id), sqlc.arg(bytes), sqlc.arg(outside_bytes),
    CASE WHEN sqlc.narg(author)::text IS NULL THEN '{}'::jsonb ELSE jsonb_build_object(sqlc.narg(author)::text, sqlc.arg(outside_bytes)::bigint) END)
ON CONFLICT (project_id) DO UPDATE SET bytes = t.bytes + excluded.bytes, outside_bytes = t.outside_bytes + excluded.outside_bytes,
    outside_by = CASE WHEN sqlc.narg(author)::text IS NULL THEN t.outside_by
        ELSE t.outside_by || jsonb_build_object(sqlc.narg(author)::text, COALESCE((t.outside_by ->> sqlc.narg(author)::text)::bigint, 0) + excluded.outside_bytes) END
RETURNING bytes, outside_bytes;

-- name: SubProjectText :exec
-- Al borrar un texto. Nunca baja de cero: lo anterior al tope no se sumó. De fuera se resta lo que el autor tenga apuntado; de
-- quien no está apuntado (o sin autor), outside_bytes.
UPDATE project_text SET bytes = GREATEST(bytes - sqlc.arg(bytes)::bigint, 0),
    outside_bytes = GREATEST(outside_bytes - CASE WHEN (outside_by ->> sqlc.narg(author)::text) IS NULL THEN sqlc.arg(outside_bytes)::bigint
        ELSE LEAST((outside_by ->> sqlc.narg(author)::text)::bigint, sqlc.arg(bytes)::bigint) END, 0),
    outside_by = CASE WHEN (outside_by ->> sqlc.narg(author)::text) IS NULL THEN outside_by
        ELSE outside_by || jsonb_build_object(sqlc.narg(author)::text, GREATEST((outside_by ->> sqlc.narg(author)::text)::bigint - sqlc.arg(bytes)::bigint, 0)) END
WHERE project_id = sqlc.arg(project_id);
