-- name: UpstreamSyncedTo :one
-- Hasta qué @N del original estaba al día el derivado en su @upto: lo traído directo y las propuestas desde el original que se
-- unieron (0: nada). De una repartida, solo si en @upto ya habían entrado todas sus partes: con una sola no está traído el rango.
SELECT GREATEST(
    (SELECT COALESCE(max(u.to_tx), 0) FROM upstream_pulls u
     WHERE u.project_id = sqlc.arg(project_id) AND u.origin_project_id = sqlc.arg(origin_id)::uuid AND u.tx <= sqlc.arg(upto)::bigint),
    (SELECT COALESCE(max(p.source_to_tx), 0) FROM proposals p
     WHERE p.project_id = sqlc.arg(project_id) AND p.source_project_id = sqlc.arg(origin_id)::uuid AND p.state = 'merged'
       AND p.merged_tx <= sqlc.arg(upto)::bigint
       AND (p.split_group IS NULL OR NOT EXISTS (SELECT 1 FROM proposals o
            WHERE o.project_id = p.project_id AND o.split_group = p.split_group
              AND (o.state <> 'merged' OR o.merged_tx IS NULL OR o.merged_tx > sqlc.arg(upto)::bigint))))
)::bigint;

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
