-- name: UpsertTrunkRecord :exec
INSERT INTO trunk_index (project_id, tx, parent, kind, of_tx, agent, model, human, motive, task, folder, files, has_notes, landed_at, declared_at, git_author)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
ON CONFLICT (project_id, tx) DO UPDATE SET
    parent = EXCLUDED.parent, kind = EXCLUDED.kind, of_tx = EXCLUDED.of_tx, agent = EXCLUDED.agent, model = EXCLUDED.model,
    human = EXCLUDED.human, motive = EXCLUDED.motive, task = EXCLUDED.task, folder = EXCLUDED.folder, files = EXCLUDED.files,
    has_notes = EXCLUDED.has_notes, landed_at = EXCLUDED.landed_at, git_author = EXCLUDED.git_author,
    declared_at = CASE WHEN EXCLUDED.declared_at IS NULL THEN NULL ELSE COALESCE(trunk_index.declared_at, EXCLUDED.declared_at) END;

-- name: CountDeclaredAfter :one
-- Cuántos cambios declarados (subidos con jig) hay por encima de un @N.
SELECT count(*) FROM trunk_index WHERE project_id = $1 AND tx > $2 AND declared_at IS NOT NULL;

-- name: ListTrunk :many
SELECT * FROM trunk_index WHERE project_id = $1 AND tx <= $2 ORDER BY tx DESC LIMIT $3;

-- name: ListTrunkByAgent :many
-- El agente no distingue mayúsculas, como al filtrar junto con texto o fechas. Lo unido desde una propuesta es de quien lo
-- propuso y de quien lo unió (también en SearchChanges, FileHistoryFiltered y DirHistoryFiltered). proposed son los de
-- autoria.Propuestos: en un derivado incluyen los copiados de su original, cuyas propuestas están allí.
SELECT * FROM trunk_index WHERE trunk_index.project_id = sqlc.arg(project_id) AND trunk_index.tx <= sqlc.arg(tx) AND (lower(agent) = lower(sqlc.arg(agent)::text)
  OR (declared_at IS NULL AND trunk_index.tx IN (SELECT pr.merged_tx FROM proposals pr
        WHERE pr.project_id = sqlc.arg(project_id) AND pr.state = 'merged' AND pr.merged_tx IS NOT NULL AND lower(pr.author_name) = lower(sqlc.arg(agent)::text)))
  OR trunk_index.tx = ANY(sqlc.arg(proposed)::bigint[]))
ORDER BY tx DESC LIMIT sqlc.arg('limit');

-- name: GetTrunkRecord :one
SELECT * FROM trunk_index WHERE project_id = $1 AND tx = $2;

-- name: GetIndexState :one
SELECT * FROM trunk_index_state WHERE project_id = $1;

-- name: SetIndexState :exec
INSERT INTO trunk_index_state (project_id, indexed_tip) VALUES ($1, $2)
ON CONFLICT (project_id) DO UPDATE SET indexed_tip = EXCLUDED.indexed_tip, refreshed_at = now();

-- name: CountTrunk :one
SELECT COALESCE(sum(changes), 0)::bigint FROM trunk_counts WHERE project_id = $1 AND kind = 'total';

-- name: ListTrunkByTxs :many
SELECT * FROM trunk_index WHERE project_id = $1 AND tx = ANY($2::bigint[]) AND tx <= $3 ORDER BY tx DESC LIMIT $4;

-- name: ListProjectsToRefresh :many
-- Los proyectos a los que les toca el refresco de este minuto: sin índice, con las rutas, la tarjeta de la galería o las
-- facetas atrasadas respecto al índice, con la tarjeta de hace más de una hora, o los de la tanda de este minuto (`slot` de
-- `slots`: el repaso de todos contra jig, por si su punta avanzó sin que nadie lo viera). Los en duda o desligados, no.
SELECT p.id FROM projects p
LEFT JOIN trunk_index_state s ON s.project_id = p.id
LEFT JOIN project_gallery g ON g.project_id = p.id
LEFT JOIN project_facets f ON f.project_id = p.id
WHERE p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL
  AND (s.project_id IS NULL
    OR s.touch_tip < s.indexed_tip
    OR g.project_id IS NULL
    OR g.computed_at < now() - interval '1 hour'
    OR g.tip <> s.touch_tip
    OR (s.touch_tip > 0 AND (f.project_id IS NULL OR (f.tip <> s.touch_tip AND f.computed_at < now() - interval '10 minutes')))
    OR ('x' || right(p.id::text, 4))::bit(16)::int % sqlc.arg(slots)::int = sqlc.arg(slot)::int);
