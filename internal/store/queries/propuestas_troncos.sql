-- name: InsertProposalTrunk :one
INSERT INTO proposal_trunks (proposal_id, gen, name, origin_tx) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: LatestProposalTrunk :one
SELECT * FROM proposal_trunks WHERE proposal_id = $1 ORDER BY gen DESC LIMIT 1;

-- name: SetProposalTrunkLanded :exec
UPDATE proposal_trunks SET rev = $2, tip = $3, paths = $4, updated_at = now() WHERE id = $1;

-- name: SetProposalTrunkSeen :exec
UPDATE proposal_trunks SET seen = $2 WHERE id = $1;

-- name: CloseProposalTrunk :one
UPDATE proposal_trunks SET closed_at = now(), close_reason = $2, updated_at = now() WHERE id = $1 AND closed_at IS NULL RETURNING *;

-- name: ListRetiredProposalTrunks :many
-- De los que jig tiene abiertos (names), los que jighub da por cerrados: se le vuelve a pedir el cierre. Los cerrados de la
-- historia solo crecen, así que no se leen todos.
SELECT t.name, t.close_reason
FROM proposal_trunks t JOIN proposals p ON p.id = t.proposal_id
WHERE p.project_id = sqlc.arg(project_id) AND t.closed_at IS NOT NULL AND t.name = ANY(sqlc.arg(names)::text[]);

-- name: ListOpenProposalTrunks :many
SELECT t.*, p.number AS proposal_number
FROM proposal_trunks t JOIN proposals p ON p.id = t.proposal_id
WHERE p.project_id = $1 AND p.state = 'open' AND t.closed_at IS NULL
ORDER BY p.number;

-- name: ListProposalsWithoutTrunkTry :many
-- Abiertas y listas (no borrador, sin aprobación de zona esperando) a las que aún no se intentó subirles esta versión al tronco.
SELECT p.number FROM proposals p
WHERE p.project_id = $1 AND p.state = 'open' AND NOT p.draft AND p.pending_approval IS NULL
  AND NOT EXISTS (SELECT 1 FROM proposal_checks k WHERE k.proposal_id = p.id AND k.rev = p.rev AND k.name = 'tronco-sync')
ORDER BY p.number
LIMIT $2;
