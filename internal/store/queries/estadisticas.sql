-- Estadísticas del proyecto (docs/diseno/ESTADISTICAS.md). Cada consulta lee como mucho un número fijo de filas por el
-- índice, tenga el tronco los cambios que tenga. Los días se cuentan en UTC.

-- El primer cambio del tronco: el @N más bajo, por la clave.
-- name: StatsFirstTrunk :one
SELECT landed_at FROM trunk_index WHERE project_id = $1 ORDER BY tx LIMIT 1;

-- Las últimas `tope` entradas del tronco; quien llama descarta las anteriores al rango.
-- name: StatsVentana :many
SELECT tx, kind, of_tx, agent, human, landed_at FROM trunk_index
WHERE project_id = $1 ORDER BY tx DESC LIMIT sqlc.arg(tope)::int;

-- La cuenta de la persona de cada @N: la del autor o, si el autor es un agente, la de quien responde por él. Un perfil oculto
-- no se nombra.
-- name: StatsCuentas :many
SELECT a.tx, (CASE WHEN u.kind = 'agent' THEN coalesce(r.handle, '') ELSE u.handle END)::text AS cuenta
FROM change_authors a
JOIN users u ON u.id = a.author_id
LEFT JOIN users r ON r.id = u.responsible_user_id AND u.kind = 'agent'
WHERE a.project_id = $1 AND a.tx = ANY(sqlc.arg(txs)::bigint[]) AND NOT coalesce(r.profile_hidden, u.profile_hidden);

-- Como StatsCuentas para otro tronco, que no está en el índice: solo lo que jighub anotó al pasar el cambio por él.
-- name: StatsCuentasDeTronco :many
SELECT a.tx, (CASE WHEN u.kind = 'agent' THEN coalesce(r.handle, '') ELSE u.handle END)::text AS cuenta
FROM change_authorship a
JOIN users u ON u.id = a.author_id
LEFT JOIN users r ON r.id = u.responsible_user_id AND u.kind = 'agent'
WHERE a.project_id = $1 AND a.trunk = sqlc.arg(trunk) AND a.tx = ANY(sqlc.arg(txs)::bigint[])
  AND NOT coalesce(r.profile_hidden, u.profile_hidden);

-- name: StatsPrimeraCorrida :one
SELECT run_ms FROM verify_runs WHERE project_id = $1 ORDER BY run_ms LIMIT 1;

-- name: StatsCorridasVerdes :many
SELECT run_ms, duration_ms, tip FROM verify_runs
WHERE project_id = $1 AND run_ms >= sqlc.arg(desde_ms)::bigint AND ok
ORDER BY run_ms DESC LIMIT sqlc.arg(tope)::int;

-- Carpetas (dos niveles) que tocó cada @N desde desde_tx. Lee como mucho `tope` filas, las más nuevas; `archivos` dice cuántas
-- leyó de cada par, para saber si se llegó al tope.
-- name: StatsRutas :many
SELECT f.tx, (CASE WHEN f.path LIKE '%/%/%' THEN split_part(f.path, '/', 1) || '/' || split_part(f.path, '/', 2) || '/'
              WHEN f.path LIKE '%/%' THEN split_part(f.path, '/', 1) || '/'
              ELSE '(raíz)' END)::text AS ruta, count(*)::int AS archivos
FROM (SELECT tx, path FROM path_touch WHERE path_touch.project_id = $1 AND tx >= sqlc.arg(desde_tx)::bigint
      ORDER BY tx DESC LIMIT sqlc.arg(tope)::int) f
GROUP BY 1, 2;

-- name: StatsChoques :many
SELECT agent, paths FROM land_clashes
WHERE project_id = $1 AND at_ms >= sqlc.arg(desde_ms)::bigint
ORDER BY at_ms DESC LIMIT sqlc.arg(tope)::int;

-- name: RecordLandClash :exec
INSERT INTO land_clashes (project_id, seq, at_ms, agent, paths) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING;

-- name: TrimLandClashes :exec
DELETE FROM land_clashes WHERE project_id = $1 AND at_ms < sqlc.arg(antes_ms)::bigint;

-- name: DiaryCursor :one
-- Hasta dónde se leyó el diario de jig de ese proyecto (internal/live/sincheck.go).
SELECT seq FROM land_diary_cursor WHERE project_id = $1;

-- name: SaveDiaryCursor :exec
INSERT INTO land_diary_cursor (project_id, seq) VALUES (sqlc.arg(project_id), sqlc.arg(seq))
ON CONFLICT (project_id) DO UPDATE SET seq = EXCLUDED.seq;

-- name: ListDiaryMarks :many
-- Hasta dónde quedó leído cada proyecto y qué versión de jighub lo leyó (internal/live/marcas.go).
SELECT project_id, marks::jsonb AS marks, COALESCE(marked_by, '')::text AS marked_by FROM land_diary_cursor WHERE marks IS NOT NULL;

-- name: SaveDiaryMarks :exec
INSERT INTO land_diary_cursor (project_id, seq, marks, marked_by)
VALUES (sqlc.arg(project_id), 0, sqlc.arg(marks)::jsonb, sqlc.arg(marked_by)::text)
ON CONFLICT (project_id) DO UPDATE SET marks = EXCLUDED.marks, marked_by = EXCLUDED.marked_by;
