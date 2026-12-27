-- La prueba de un pedido (internal/issues/pedido_prueba.go).

-- name: LatestRequestProof :one
SELECT * FROM request_proofs
WHERE project_id = sqlc.arg(project_id) AND removed_at IS NULL
  AND (issue_number = ANY (sqlc.arg(numbers)::int[]) OR change_tx = ANY (sqlc.arg(txs)::bigint[]))
ORDER BY created_at DESC, rev DESC LIMIT 1;

-- name: ListRequestProofs :many
-- La vigente primero y detrás las que reemplazó: sus capturas tampoco son «lo que te dejó».
SELECT * FROM request_proofs
WHERE project_id = sqlc.arg(project_id) AND removed_at IS NULL
  AND (issue_number = ANY (sqlc.arg(numbers)::int[]) OR change_tx = ANY (sqlc.arg(txs)::bigint[]))
ORDER BY created_at DESC, rev DESC;

-- name: ListRequestProofsCovering :many
-- De las versiones de cada ancla solo cuenta la última; de esas, la más nueva de cada @N pedido.
SELECT p.* FROM request_proofs p
WHERE p.project_id = sqlc.arg(project_id) AND p.id IN (
    SELECT DISTINCT ON (c.tx) r.id FROM request_proofs r CROSS JOIN LATERAL unnest(r.changes) AS c(tx)
    WHERE r.project_id = sqlc.arg(project_id) AND r.removed_at IS NULL AND r.changes && sqlc.arg(txs)::bigint[]
      AND c.tx = ANY (sqlc.arg(txs)::bigint[])
      AND NOT EXISTS (SELECT 1 FROM request_proofs n WHERE n.project_id = r.project_id AND n.removed_at IS NULL
          AND n.issue_number IS NOT DISTINCT FROM r.issue_number AND n.change_tx IS NOT DISTINCT FROM r.change_tx
          AND (n.created_at, n.rev) > (r.created_at, r.rev))
    ORDER BY c.tx, r.created_at DESC, r.rev DESC)
ORDER BY p.created_at DESC, p.rev DESC;

-- name: LastRequestProofRev :one
-- Cuenta también las escondidas: un número de versión no se repite.
SELECT coalesce(max(rev), 0)::int FROM request_proofs
WHERE project_id = sqlc.arg(project_id) AND (issue_number = ANY (sqlc.arg(numbers)::int[]) OR change_tx = ANY (sqlc.arg(txs)::bigint[]));

-- name: InsertRequestProof :one
INSERT INTO request_proofs (project_id, issue_number, change_tx, rev, what, try_url, shots, changes, created_by, owner_id, created_by_name, agent)
VALUES (sqlc.arg(project_id), sqlc.narg(issue_number), sqlc.narg(change_tx), sqlc.arg(rev), sqlc.arg(what), sqlc.arg(try_url),
        sqlc.arg(shots), sqlc.arg(changes), sqlc.arg(created_by), sqlc.arg(owner_id), sqlc.arg(created_by_name), sqlc.arg(agent))
RETURNING *;

-- name: TrimRequestProofs :exec
DELETE FROM request_proofs d
WHERE d.project_id = sqlc.arg(project_id)
  AND (d.issue_number = ANY (sqlc.arg(numbers)::int[]) OR d.change_tx = ANY (sqlc.arg(txs)::bigint[]))
  AND d.id NOT IN (SELECT k.id FROM request_proofs k
      WHERE k.project_id = sqlc.arg(project_id)
        AND (k.issue_number = ANY (sqlc.arg(numbers)::int[]) OR k.change_tx = ANY (sqlc.arg(txs)::bigint[]))
      ORDER BY k.created_at DESC, k.rev DESC LIMIT sqlc.arg(keep)::int);

-- name: HideRequestProofs :exec
UPDATE request_proofs SET removed_at = now()
WHERE project_id = sqlc.arg(project_id) AND removed_at IS NULL
  AND (issue_number = ANY (sqlc.arg(numbers)::int[]) OR change_tx = ANY (sqlc.arg(txs)::bigint[]));

-- name: DeleteRequestProofs :exec
DELETE FROM request_proofs
WHERE project_id = sqlc.arg(project_id)
  AND (issue_number = ANY (sqlc.arg(numbers)::int[]) OR change_tx = ANY (sqlc.arg(txs)::bigint[]));

-- name: ListRequestFilesByID :many
SELECT * FROM request_files WHERE project_id = sqlc.arg(project_id) AND id = ANY (sqlc.arg(ids)::uuid[]);
