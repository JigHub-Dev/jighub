-- Galería del inicio (migración 20261231250000_galeria.sql). Las filas de project_gallery las escribe gallery.Refresh; la
-- portada subida, los ajustes del proyecto. La lista que pinta `/` está en community.Gallery.

-- name: GetProjectGallery :one
SELECT * FROM project_gallery WHERE project_id = $1;

-- name: UpsertProjectGallery :exec
INSERT INTO project_gallery (project_id, summary, image, changed_at, score, sunk, tip, computed_at)
VALUES (@project_id, @summary, @image, @changed_at, @score, @sunk, @tip, now())
ON CONFLICT (project_id) DO UPDATE SET summary = EXCLUDED.summary, image = EXCLUDED.image, changed_at = EXCLUDED.changed_at,
    score = EXCLUDED.score, sunk = EXCLUDED.sunk, tip = EXCLUDED.tip, computed_at = now();

-- name: LastLand :one
SELECT landed_at FROM trunk_index WHERE project_id = $1 AND kind = 'land' ORDER BY tx DESC LIMIT 1;

-- name: GetProjectCover :one
SELECT mime, data, version FROM project_covers WHERE project_id = $1;

-- name: GetProjectCoverVersion :one
SELECT version FROM project_covers WHERE project_id = $1;

-- name: UpsertProjectCover :exec
INSERT INTO project_covers (project_id, mime, data, version, uploaded_by, uploaded_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (project_id) DO UPDATE SET mime = EXCLUDED.mime, data = EXCLUDED.data, version = EXCLUDED.version,
    uploaded_by = EXCLUDED.uploaded_by, uploaded_at = now();

-- name: DeleteProjectCover :execrows
DELETE FROM project_covers WHERE project_id = $1;

-- name: RefreshProjectFigures :exec
-- Las cifras de la ventana de «En movimiento» (14 días, community.WindowDays), en una sola foto.
INSERT INTO project_figures (project_id, tip, lands, reverts, reviewed, runs, runs_ok, last_ok_ms, computed_at)
SELECT p.id,
       COALESCE((SELECT s.indexed_tip FROM trunk_index_state s WHERE s.project_id = p.id), 0),
       (SELECT count(*) FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land' AND t.landed_at > now() - interval '14 days'),
       (SELECT count(*) FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land' AND t.landed_at > now() - interval '14 days'
            AND EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx)),
       (SELECT count(*) FROM trunk_index t WHERE t.project_id = p.id AND t.kind = 'land' AND t.landed_at > now() - interval '14 days'
            AND EXISTS (SELECT 1 FROM land_reviews lr WHERE lr.project_id = t.project_id AND lr.tx = t.tx AND lr.state = 'ok' AND lr.reviewer_kind <> 'agent' AND lr.withdrawn_at IS NULL)),
       (SELECT count(*) FROM verify_runs v WHERE v.project_id = p.id AND v.run_ms > (extract(epoch FROM now() - interval '14 days') * 1000)::bigint),
       (SELECT count(*) FROM verify_runs v WHERE v.project_id = p.id AND v.run_ms > (extract(epoch FROM now() - interval '14 days') * 1000)::bigint AND v.ok),
       (SELECT max(v.run_ms + v.duration_ms) FROM verify_runs v WHERE v.project_id = p.id AND v.ok),
       now()
FROM projects p WHERE p.id = sqlc.arg(project_id)
ON CONFLICT (project_id) DO UPDATE SET tip = EXCLUDED.tip, lands = EXCLUDED.lands, reverts = EXCLUDED.reverts, reviewed = EXCLUDED.reviewed,
    runs = EXCLUDED.runs, runs_ok = EXCLUDED.runs_ok, last_ok_ms = EXCLUDED.last_ok_ms, computed_at = now();
