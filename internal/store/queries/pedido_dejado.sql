-- Lo dejado en un pedido (internal/issues/pedido_dejado.go).

-- name: RequestLandExists :one
SELECT EXISTS (SELECT 1 FROM trunk_index WHERE project_id = sqlc.arg(project_id) AND tx = sqlc.arg(tx) AND kind = 'land');

-- name: ListRequestFiles :many
SELECT * FROM request_files
WHERE project_id = sqlc.arg(project_id) AND removed_at IS NULL
  AND (issue_number = ANY (sqlc.arg(numbers)::int[]) OR change_tx = ANY (sqlc.arg(txs)::bigint[]))
ORDER BY created_at, lower(name);

-- name: FindRequestFile :one
-- Con lo quitado: dejar otra vez el mismo nombre lo devuelve con una versión más.
SELECT * FROM request_files
WHERE project_id = sqlc.arg(project_id) AND lower(name) = lower(sqlc.arg(name)::text)
  AND (issue_number = ANY (sqlc.arg(numbers)::int[]) OR change_tx = ANY (sqlc.arg(txs)::bigint[]))
ORDER BY (removed_at IS NULL) DESC, updated_at DESC LIMIT 1;

-- name: GetRequestFile :one
SELECT * FROM request_files WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: CountRequestFiles :one
SELECT count(*)::int AS files, COALESCE(sum(bytes), 0)::bigint AS bytes FROM request_files
WHERE project_id = sqlc.arg(project_id) AND removed_at IS NULL AND id <> sqlc.arg(other_than)
  AND (issue_number = ANY (sqlc.arg(numbers)::int[]) OR change_tx = ANY (sqlc.arg(txs)::bigint[]));

-- name: InsertRequestFile :one
INSERT INTO request_files (project_id, issue_number, change_tx, name, bytes, created_by, owner_id, created_by_name, agent)
VALUES (sqlc.arg(project_id), sqlc.narg(issue_number), sqlc.narg(change_tx), sqlc.arg(name), sqlc.arg(bytes), sqlc.arg(created_by),
        sqlc.arg(owner_id), sqlc.arg(created_by_name), sqlc.arg(agent))
RETURNING *;

-- name: ReviseRequestFile :one
UPDATE request_files SET rev = rev + 1, bytes = sqlc.arg(bytes), removed_at = NULL, updated_at = now()
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id)
RETURNING *;

-- name: InsertRequestFileVersion :exec
INSERT INTO request_file_versions (file_id, project_id, rev, data, by_id, by_name)
VALUES (sqlc.arg(file_id), sqlc.arg(project_id), sqlc.arg(rev), sqlc.arg(data), sqlc.arg(by_id), sqlc.arg(by_name));

-- name: TrimRequestFileVersions :exec
DELETE FROM request_file_versions WHERE project_id = sqlc.arg(project_id) AND file_id = sqlc.arg(file_id) AND rev <= sqlc.arg(rev);

-- name: GetRequestFileData :one
SELECT data FROM request_file_versions WHERE project_id = sqlc.arg(project_id) AND file_id = sqlc.arg(file_id) AND rev = sqlc.arg(rev);

-- name: ListRequestFileVersions :many
SELECT rev, octet_length(data)::bigint AS bytes, by_name, created_at FROM request_file_versions
WHERE project_id = sqlc.arg(project_id) AND file_id = sqlc.arg(file_id) ORDER BY rev DESC;

-- name: HideRequestFile :exec
UPDATE request_files SET removed_at = now() WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND removed_at IS NULL;

-- name: DeleteRequestFile :exec
DELETE FROM request_files WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: ExportRequestFiles :many
-- Para la exportación del proyecto. Sin el contenido: se pide de uno en uno (GetRequestFileData), solo lo que cabe.
SELECT id, issue_number, change_tx, name, rev, bytes, created_by_name, updated_at FROM request_files
WHERE project_id = sqlc.arg(project_id) AND removed_at IS NULL ORDER BY created_at, lower(name);

-- name: ExportRequestProofs :many
-- Para la exportación del proyecto: de cada ancla, la prueba vigente.
SELECT DISTINCT ON (issue_number, change_tx) issue_number, change_tx, rev, what, try_url, shots, changes, created_by_name, created_at
FROM request_proofs
WHERE project_id = sqlc.arg(project_id) AND removed_at IS NULL
ORDER BY issue_number, change_tx, created_at DESC, rev DESC;

-- name: RequestHasDelivery :one
-- Si en el issue, o en una de sus sub-issues, dejaron una prueba o archivos: su página enlaza entonces el pedido.
WITH n AS (
    SELECT sqlc.arg(number)::int AS number
    UNION ALL
    SELECT c.number FROM issues pa JOIN issue_parents x ON x.parent_id = pa.id JOIN issues c ON c.id = x.child_id
    WHERE pa.project_id = sqlc.arg(project_id) AND pa.number = sqlc.arg(number)::int AND c.project_id = pa.project_id
)
SELECT (EXISTS (SELECT 1 FROM request_proofs r JOIN n ON n.number = r.issue_number WHERE r.project_id = sqlc.arg(project_id) AND r.removed_at IS NULL)
    OR EXISTS (SELECT 1 FROM request_files f JOIN n ON n.number = f.issue_number WHERE f.project_id = sqlc.arg(project_id) AND f.removed_at IS NULL))::bool;
