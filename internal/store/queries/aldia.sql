-- name: UpstreamSyncedTo :many
-- Los tramos del original que el derivado tenía en su @upto, ordenados por su comienzo: lo traído directo (una fila, desde 0) y
-- las propuestas desde el `principal` del original que se unieron. Hasta dónde está al día lo dice syncedAt: un tramo solo cuenta
-- si empieza donde ya se iba. De una repartida, solo si en @upto ya habían entrado todas sus partes: con una sola no está traído.
SELECT 0::bigint AS from_tx, COALESCE(max(u.to_tx), 0)::bigint AS to_tx FROM upstream_pulls u
WHERE u.project_id = sqlc.arg(project_id) AND u.origin_project_id = sqlc.arg(origin_id)::uuid AND u.tx <= sqlc.arg(upto)::bigint
UNION ALL
SELECT p.source_from_tx::bigint, p.source_to_tx::bigint FROM proposals p
WHERE p.project_id = sqlc.arg(project_id) AND p.source_project_id = sqlc.arg(origin_id)::uuid AND p.state = 'merged'
  AND p.source_trunk = '' AND p.source_from_tx IS NOT NULL AND p.source_to_tx IS NOT NULL
  AND p.merged_tx <= sqlc.arg(upto)::bigint
  AND (p.split_group IS NULL OR NOT EXISTS (SELECT 1 FROM proposals o
       WHERE o.project_id = p.project_id AND o.split_group = p.split_group
         AND (o.state <> 'merged' OR o.merged_tx IS NULL OR o.merged_tx > sqlc.arg(upto)::bigint)))
ORDER BY from_tx;

-- name: ListJoinedFromSource :many
-- Lo que de source_id (por su tronco source_trunk) ya entró en project_id hasta su @upto, ruta por ruta y en orden de entrada.
-- undone: consta que se deshizo (con «Deshacer #N» o con una reversión de jig). Si sigue puesto lo dice el contenido
-- (unido.go); esto solo decide cuando las líneas no bastan.
-- final: la ruta va en la versión que entró. Las otras son de la última versión que vino del derivado y ya no iban en la que
-- entró (se resolvió a mano, quizá con otro nombre).
SELECT c.path, c.old_path, (r.rev = p.rev)::boolean AS final, p.source_from_tx::bigint AS from_tx, p.source_to_tx::bigint AS to_tx, p.merged_tx::bigint AS merged_tx,
  (EXISTS (SELECT 1 FROM proposal_undos u WHERE u.project_id = p.project_id AND u.of_tx = p.merged_tx)
    OR EXISTS (SELECT 1 FROM trunk_index t WHERE t.project_id = p.project_id AND t.of_tx = p.merged_tx AND t.kind = 'revert')
    OR EXISTS (SELECT 1 FROM trunk_index d WHERE d.project_id = p.project_id AND d.of_tx = p.merged_tx AND d.kind = 'import'))::boolean AS undone
FROM proposals p
JOIN proposal_revisions r ON r.proposal_id = p.id AND (r.rev = p.rev OR r.rev = (
    SELECT max(o.rev) FROM proposal_revisions o WHERE o.proposal_id = p.id AND o.source_project_id = p.source_project_id))
JOIN proposal_changes c ON c.revision_id = r.id
WHERE p.project_id = sqlc.arg(project_id) AND p.source_project_id = sqlc.arg(source_id)::uuid AND p.source_trunk = sqlc.arg(source_trunk)
  AND p.state = 'merged' AND p.merged_tx <= sqlc.arg(upto)::bigint AND p.source_from_tx IS NOT NULL AND p.source_to_tx IS NOT NULL
ORDER BY p.merged_tx, p.number, c.position;

-- name: ListHeldUpstreamPulls :many
-- Lo traído que todavía no consta que entrara: espera (o esperó) una aprobación de zona.
SELECT id, approval FROM upstream_pulls WHERE project_id = $1 AND origin_project_id = $2 AND tx IS NULL AND approval <> '' ORDER BY created_at;

-- name: InsertUpstreamPull :one
INSERT INTO upstream_pulls (project_id, origin_project_id, from_tx, to_tx, tx, approval, contributors, motive, excluded)
VALUES (sqlc.arg(project_id), sqlc.arg(origin_project_id), sqlc.arg(from_tx), sqlc.arg(to_tx), sqlc.narg(tx), sqlc.arg(approval), sqlc.arg(contributors),
        sqlc.arg(motive), sqlc.arg(excluded))
RETURNING id;

-- name: SetUpstreamPullApproval :exec
UPDATE upstream_pulls SET approval = sqlc.arg(approval) WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id);

-- name: ListUpstreamExcluded :many
-- Rutas que se dejaron fuera en lo traído entre dos @N del derivado (after, upto]: lo que el original cambió en ellas en ese
-- tramo no está en el derivado. Lo excluido antes del tramo ya viene en su punto de partida y no cuenta.
SELECT DISTINCT unnest(excluded)::text AS path FROM upstream_pulls
WHERE project_id = sqlc.arg(project_id) AND origin_project_id = sqlc.arg(origin_id)::uuid
  AND tx > sqlc.arg(after)::bigint AND tx <= sqlc.arg(upto)::bigint;

-- name: SetUpstreamPullTx :exec
UPDATE upstream_pulls SET tx = sqlc.arg(tx)::bigint WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id);

-- name: SetUpstreamPullTxByApproval :exec
-- Al decidirse una aprobación que ya entró.
UPDATE upstream_pulls SET tx = sqlc.arg(tx)::bigint WHERE project_id = sqlc.arg(project_id) AND approval = sqlc.arg(approval)::text AND tx IS NULL;

-- name: DeleteUpstreamPullByApproval :exec
-- Al rechazarse o retirarse: nada entró.
DELETE FROM upstream_pulls WHERE project_id = sqlc.arg(project_id) AND approval = sqlc.arg(approval)::text AND tx IS NULL;

-- name: DeleteUpstreamPull :exec
DELETE FROM upstream_pulls WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id);
