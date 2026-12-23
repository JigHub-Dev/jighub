-- Notas del enjambre (migración 20261234310000_notas_del_enjambre.sql, internal/issues/notas_enjambre.go).
-- «Vigente»: sin retirar y sin caducar (lo fijado no caduca).

-- name: SwarmNoteCounts :one
SELECT count(*) AS total, count(*) FILTER (WHERE owner = sqlc.arg(owner)::uuid) AS by_owner
FROM swarm_notes
WHERE project_id = sqlc.arg(project_id) AND obsolete_at IS NULL AND (pinned OR expires_at > sqlc.arg(now)::timestamptz);

-- name: SwarmNoteSame :many
-- La vigente que ya dice lo mismo en el mismo sitio: no se repite.
SELECT id FROM swarm_notes
WHERE project_id = sqlc.arg(project_id) AND path = sqlc.arg(path) AND body = sqlc.arg(body)
  AND obsolete_at IS NULL AND (pinned OR expires_at > sqlc.arg(now)::timestamptz)
ORDER BY created_at
LIMIT 1;

-- name: SwarmNoteInsert :one
INSERT INTO swarm_notes (project_id, path, body, hidden, agent, author, author_name, owner, created_at, expires_at)
VALUES (sqlc.arg(project_id), sqlc.arg(path), sqlc.arg(body), sqlc.arg(hidden), sqlc.arg(agent), sqlc.narg(author),
    sqlc.arg(author_name), sqlc.arg(owner), sqlc.arg(created_at), sqlc.arg(expires_at))
RETURNING id;

-- name: SwarmNoteList :many
-- Las vigentes primero (fijadas delante, luego las nuevas). Con `everything`, también las retiradas y las caducadas. Con `id`,
-- solo esa.
SELECT n.id, n.path, n.body, n.hidden, n.agent, n.author, n.author_name, n.pinned, n.created_at, n.expires_at, n.obsolete_at,
    n.obsolete_why, COALESCE(pu.handle::text, '')::text AS pinned_handle, COALESCE(ou.handle::text, '')::text AS retired_handle
FROM swarm_notes n
LEFT JOIN users pu ON pu.id = n.pinned_by
LEFT JOIN users ou ON ou.id = n.obsolete_by
WHERE n.project_id = sqlc.arg(project_id)
  AND (sqlc.narg(id)::uuid IS NULL OR n.id = sqlc.narg(id)::uuid)
  AND (sqlc.arg(everything)::boolean OR (n.obsolete_at IS NULL AND (n.pinned OR n.expires_at > sqlc.arg(now)::timestamptz)))
ORDER BY (n.obsolete_at IS NOT NULL OR (NOT n.pinned AND n.expires_at <= sqlc.arg(now)::timestamptz)), n.pinned DESC,
    n.created_at DESC, n.id
LIMIT sqlc.arg(max_rows)::int;

-- name: SwarmNoteDelete :execrows
DELETE FROM swarm_notes WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: SwarmNoteRetire :execrows
UPDATE swarm_notes SET obsolete_at = sqlc.arg(now)::timestamptz, obsolete_by = sqlc.arg(user_id)::uuid,
    obsolete_why = sqlc.arg(why), pinned = false, pinned_by = NULL
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND obsolete_at IS NULL;

-- name: SwarmNotePin :execrows
-- Fijarla la devuelve a la vida: deja de estar retirada.
UPDATE swarm_notes SET pinned = true, pinned_by = sqlc.arg(user_id)::uuid, obsolete_at = NULL, obsolete_by = NULL, obsolete_why = ''
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: SwarmNoteUnpin :execrows
UPDATE swarm_notes SET pinned = false, pinned_by = NULL
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: SwarmNotesPurge :exec
-- De lo que ya no vale se guardan las `keep` más nuevas: retirar y volver a escribir no hace crecer la tabla sin fin.
DELETE FROM swarm_notes WHERE id IN (
    SELECT d.id FROM swarm_notes d
    WHERE d.project_id = sqlc.arg(project_id)
      AND (d.obsolete_at IS NOT NULL OR (NOT d.pinned AND d.expires_at <= sqlc.arg(now)::timestamptz))
    ORDER BY d.created_at DESC, d.id
    OFFSET sqlc.arg(keep)::int
);
