-- Consultas de la experiencia de Código: índice de rutas tocadas, caché de autoría y listas para la paleta.

-- name: DeletePathTouchesAt :exec
DELETE FROM path_touch WHERE project_id = $1 AND tx = $2;

-- name: InsertPathTouches :exec
-- Los archivos que tocó un @N, de una vez (touches es un arreglo json de {path, op, size}). No es COPY: PostgreSQL no admite
-- `COPY FROM` en una tabla con seguridad por filas, aunque el rol sea su dueño y la política deje pasar la fila. Si la web y
-- la cola indexan el mismo @N a la vez, la segunda escritura no choca.
INSERT INTO path_touch (project_id, path, tx, op, size)
SELECT @project_id::uuid, t.path, @tx::bigint, t.op, t.size
FROM jsonb_to_recordset(@touches::jsonb) AS t(path text, op text, size bigint)
ON CONFLICT (project_id, path, tx) DO NOTHING;

-- name: CutPathTouchTxs :many
-- Los @N de los que se guardaron solo las 1000 rutas que lista `show` de jig (`files` dice cuántas tocó cada uno).
SELECT i.tx FROM trunk_index i
WHERE i.project_id = $1 AND i.files > 1000
  AND (SELECT count(*) FROM path_touch t WHERE t.project_id = i.project_id AND t.tx = i.tx) = 1000
ORDER BY i.tx;

-- name: SetTouchTip :exec
-- Si retrocede (se sustituyó la historia o se volvió atrás), lo apuntado del índice de símbolos deja de valer.
UPDATE trunk_index_state SET touch_tip = $2,
    symbol_tx = CASE WHEN $2 < symbol_tx THEN 0 ELSE symbol_tx END,
    symbol_epoch = symbol_epoch + CASE WHEN $2 < touch_tip THEN 1 ELSE 0 END
WHERE project_id = $1;

-- name: LatestTouch :one
SELECT tx, op, size FROM path_touch WHERE project_id = $1 AND path = $2 AND tx <= $3 ORDER BY tx DESC LIMIT 1;

-- name: LatestTouches :many
-- LatestTouch de muchas rutas a la vez, para filtrar resultados por quién las tocó.
SELECT DISTINCT ON (path) path, tx FROM path_touch
WHERE project_id = @project_id AND path = ANY(@paths::text[]) AND tx <= @tx
ORDER BY path, tx DESC;

-- name: FileHistory :many
SELECT t.tx, t.op, t.size, i.kind, i.of_tx, i.agent, i.model, i.motive, i.task, i.has_notes, i.landed_at, i.human, i.declared_at, i.git_author
FROM path_touch t
JOIN trunk_index i ON i.project_id = t.project_id AND i.tx = t.tx
WHERE t.project_id = $1 AND t.path = $2 AND t.tx <= $3
ORDER BY t.tx DESC
LIMIT $4;

-- name: CountFileRange :one
-- Cuántos cambios de (after_tx, tx] tocaron el archivo: el total de un rango cuando FileHistory no los trae todos.
SELECT count(*) FROM path_touch t
JOIN trunk_index i ON i.project_id = t.project_id AND i.tx = t.tx
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.path = sqlc.arg(path)::text
  AND t.tx > sqlc.arg(after_tx)::bigint AND t.tx <= sqlc.arg(tx)::bigint;

-- name: CountDirRange :one
-- CountFileRange de una carpeta (prefijo "dir/"): cada cambio cuenta una vez, toque los archivos que toque.
SELECT count(DISTINCT t.tx) FROM path_touch t
JOIN trunk_index i ON i.project_id = t.project_id AND i.tx = t.tx
WHERE t.project_id = sqlc.arg(project_id)::uuid
  AND t.path ~>=~ sqlc.arg(prefix)::text AND t.path ~<~ (left(sqlc.arg(prefix)::text, -1) || '0')
  AND t.tx > sqlc.arg(after_tx)::bigint AND t.tx <= sqlc.arg(tx)::bigint;

-- Buscar archivos por nombre sale de path_current (una fila por ruta, la mantiene un disparador de path_touch): los que existen
-- según lo último indexado. Lo que tiene un toque posterior a @tx (se restauró jig a un @N anterior, o el índice va por delante de
-- quien pregunta) solo sale si ya existía en @tx.

-- name: PathsByNamePrefix :many
-- Archivos cuyo nombre (sin carpeta, en minúsculas) empieza por el texto; high es low seguido de U+10FFFF. El rango usa
-- path_current_name también con seguridad por filas (`LIKE` no es «leakproof»). El nombre exacto sale el primero.
SELECT c.path FROM path_current c
WHERE c.project_id = @project_id AND c.live AND c.name_lower ~>=~ @low::text AND c.name_lower ~<~ @high::text
  AND (c.tx <= @tx::bigint OR (SELECT t.op FROM path_touch t WHERE t.project_id = c.project_id AND t.path = c.path AND t.tx <= @tx::bigint ORDER BY t.tx DESC LIMIT 1) <> 'delete')
ORDER BY c.name_lower USING ~<~
LIMIT @lim::int;

-- name: PathsMatching :many
-- Archivos cuya ruta en minúsculas cumple todos los patrones LIKE. Recorre los del proyecto hasta juntar @lim.
SELECT c.path FROM path_current c
WHERE c.project_id = @project_id AND c.live AND lower(c.path) LIKE ALL(@patterns::text[])
  AND (c.tx <= @tx::bigint OR (SELECT t.op FROM path_touch t WHERE t.project_id = c.project_id AND t.path = c.path AND t.tx <= @tx::bigint ORDER BY t.tx DESC LIMIT 1) <> 'delete')
LIMIT @lim::int;

-- name: PathsLoose :many
-- Como PathsMatching con expresiones regulares: las letras sueltas en el nombre («pltgo» encuentra paleta.go).
SELECT c.path FROM path_current c
WHERE c.project_id = @project_id AND c.live AND lower(c.path) ~ ALL(@patterns::text[])
  AND (c.tx <= @tx::bigint OR (SELECT t.op FROM path_touch t WHERE t.project_id = c.project_id AND t.path = c.path AND t.tx <= @tx::bigint ORDER BY t.tx DESC LIMIT 1) <> 'delete')
LIMIT @lim::int;

-- name: GetTrunkRecords :many
SELECT * FROM trunk_index WHERE project_id = $1 AND tx = ANY(@txs::bigint[]);

-- name: ListTrunkBetween :many
SELECT * FROM trunk_index WHERE project_id = $1 AND tx > $2 AND tx <= $3 ORDER BY tx DESC LIMIT $4;

-- name: CountTrunkRange :one
SELECT count(*) FROM trunk_index WHERE project_id = $1 AND tx > $2 AND tx <= $3;

-- name: ListAgentsByUse :many
-- De trunk_counts (disparadores de trunk_index): no suma la historia en cada visita.
SELECT name AS agent, changes, last_tx FROM trunk_counts
WHERE project_id = $1 AND kind = 'agent' ORDER BY last_tx DESC LIMIT $2;

-- name: ListTasksByUse :many
SELECT name AS task, changes, last_tx FROM trunk_counts
WHERE project_id = $1 AND kind = 'task' ORDER BY last_tx DESC LIMIT $2;

-- name: SearchChanges :many
-- Cambios cuyo motivo o tarea contienen el texto (sin distinguir mayúsculas), con filtros opcionales de agente, tarea y de un
-- conjunto de @N (los que llevan una etiqueta: only = true y txs). after_tx deja fuera los @N hasta él (0: ninguno).
SELECT * FROM trunk_index
WHERE trunk_index.project_id = @project_id AND trunk_index.tx > @after_tx::bigint
  AND (@agent::text = '' OR lower(agent) = lower(@agent)
    OR (declared_at IS NULL AND trunk_index.tx IN (SELECT pr.merged_tx FROM proposals pr
        WHERE pr.project_id = @project_id AND pr.state = 'merged' AND pr.merged_tx IS NOT NULL AND lower(pr.author_name) = lower(@agent)))
    OR trunk_index.tx = ANY(@proposed::bigint[]))
  AND (@task::text = '' OR task ILIKE '%' || @task || '%')
  AND (NOT @restrict::boolean OR tx = ANY(@txs::bigint[]))
  AND (@q::text = '' OR (motive ILIKE '%' || @q || '%' AND (declared_at IS NULL OR motive <> 'motivo no publicado')) OR task ILIKE '%' || @q || '%' OR agent ILIKE '%' || @q || '%')
ORDER BY tx DESC
LIMIT @lim;

-- name: GetBlame :one
SELECT * FROM blame_cache WHERE project_id = $1 AND path = $2 AND tx = $3;

-- name: PutBlame :exec
INSERT INTO blame_cache (project_id, path, tx, n_lines, runs, truncated, renamed_from)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (project_id, path, tx) DO UPDATE SET n_lines = EXCLUDED.n_lines, runs = EXCLUDED.runs,
    truncated = EXCLUDED.truncated, renamed_from = EXCLUDED.renamed_from, computed_at = now();

-- name: GetMoveDiff :one
SELECT data, (used_at < now() - interval '1 day')::boolean AS stale FROM move_diff_cache
WHERE project_id = $1 AND scope = $2 AND tx = $3 AND path = $4;

-- name: TouchMoveDiff :exec
UPDATE move_diff_cache SET used_at = now() WHERE project_id = $1 AND scope = $2 AND tx = $3 AND path = $4;

-- name: TrimMoveDiffs :execrows
-- Deja de un proyecto lo usado más recientemente que quepa en @keep bytes; solo recorre lo suyo.
DELETE FROM move_diff_cache c USING (
    SELECT o.scope, o.tx, o.path,
        sum(octet_length(o.data)) OVER (ORDER BY o.used_at DESC, o.computed_at DESC, o.scope, o.tx, o.path) AS held
    FROM move_diff_cache o WHERE o.project_id = @project_id
) k
WHERE c.project_id = @project_id AND c.scope = k.scope AND c.tx = k.tx AND c.path = k.path AND k.held > @keep::bigint;

-- name: PutMoveDiff :one
-- El diff de un @N no cambia: quien llega segundo no escribe nada. Devuelve lo que ocupa ahora el proyecto, 0 si no escribió.
WITH put AS (
    INSERT INTO move_diff_cache (project_id, scope, tx, path, data) VALUES ($1, $2, $3, $4, $5)
    ON CONFLICT (project_id, scope, tx, path) DO NOTHING
    RETURNING project_id, octet_length(data) AS n
), total AS (
    INSERT INTO move_diff_size AS s (project_id, bytes) SELECT project_id, n FROM put
    ON CONFLICT (project_id) DO UPDATE SET bytes = s.bytes + EXCLUDED.bytes
    RETURNING bytes
)
SELECT coalesce((SELECT bytes FROM total), 0)::bigint AS bytes;

-- name: DirHistory :many
-- Cambios que tocaron algo dentro de una carpeta (prefijo "dir/"; "" es la raíz), con cuántos archivos suyos tocaron. Se recorre
-- el tronco del más nuevo al más viejo y se para al llenar la página: agrupar path_touch entero costaba lo que pese la historia.
-- Lo que empieza por el prefijo es lo que va desde él hasta él con «0» en lugar de la última «/», y ese rango usa los índices.
SELECT i.tx, i.kind, i.of_tx, i.agent, i.model, i.motive, i.task, i.has_notes, i.landed_at,
    (CASE WHEN $2::text = '' THEN i.files ELSE (
        SELECT count(*) FROM path_touch c
        WHERE c.project_id = i.project_id AND c.tx = i.tx AND c.path ~>=~ $2::text AND c.path ~<~ (left($2::text, -1) || '0')
    ) END)::int AS files,
    i.human, i.declared_at, i.git_author
FROM trunk_index i
WHERE i.project_id = $1 AND i.tx <= $3
  AND ($2::text = '' OR EXISTS (
        SELECT 1 FROM path_touch t
        WHERE t.project_id = i.project_id AND t.tx = i.tx AND t.path ~>=~ $2::text AND t.path ~<~ (left($2::text, -1) || '0')))
ORDER BY i.tx DESC
LIMIT $4;

-- name: FileHistoryFiltered :many
-- FileHistory con los filtros de la historia: agente y persona sin distinguir mayúsculas («» no filtra) y landed_at en [since, until). Las mismas
-- columnas y en el mismo orden, que Go convierte una fila en la otra.
SELECT t.tx, t.op, t.size, i.kind, i.of_tx, i.agent, i.model, i.motive, i.task, i.has_notes, i.landed_at, i.human, i.declared_at, i.git_author
FROM path_touch t
JOIN trunk_index i ON i.project_id = t.project_id AND i.tx = t.tx
WHERE t.project_id = sqlc.arg(project_id) AND t.path = sqlc.arg(path) AND t.tx <= sqlc.arg(tx)
  AND (sqlc.arg(agent)::text = '' OR lower(i.agent) = lower(sqlc.arg(agent)::text)
    OR (i.declared_at IS NULL AND i.tx IN (SELECT pr.merged_tx FROM proposals pr
        WHERE pr.project_id = sqlc.arg(project_id) AND pr.state = 'merged' AND pr.merged_tx IS NOT NULL AND lower(pr.author_name) = lower(sqlc.arg(agent)::text)))
    OR i.tx = ANY(sqlc.arg(proposed)::bigint[]))
  AND (sqlc.arg(human)::text = '' OR lower(i.human) = lower(sqlc.arg(human)::text))
  AND i.landed_at >= sqlc.arg(since)::timestamptz AND i.landed_at < sqlc.arg(until)::timestamptz
ORDER BY t.tx DESC
LIMIT sqlc.arg(lim);

-- name: DirHistoryFiltered :many
-- DirHistory con los mismos filtros. Las columnas y su orden, los de DirHistory.
SELECT i.tx, i.kind, i.of_tx, i.agent, i.model, i.motive, i.task, i.has_notes, i.landed_at,
    (CASE WHEN sqlc.arg(prefix)::text = '' THEN i.files ELSE (
        SELECT count(*) FROM path_touch c
        WHERE c.project_id = i.project_id AND c.tx = i.tx AND c.path ~>=~ sqlc.arg(prefix)::text AND c.path ~<~ (left(sqlc.arg(prefix)::text, -1) || '0')
    ) END)::int AS files,
    i.human, i.declared_at, i.git_author
FROM trunk_index i
WHERE i.project_id = sqlc.arg(project_id) AND i.tx <= sqlc.arg(tx)
  AND (sqlc.arg(agent)::text = '' OR lower(i.agent) = lower(sqlc.arg(agent)::text)
    OR (i.declared_at IS NULL AND i.tx IN (SELECT pr.merged_tx FROM proposals pr
        WHERE pr.project_id = sqlc.arg(project_id) AND pr.state = 'merged' AND pr.merged_tx IS NOT NULL AND lower(pr.author_name) = lower(sqlc.arg(agent)::text)))
    OR i.tx = ANY(sqlc.arg(proposed)::bigint[]))
  AND (sqlc.arg(human)::text = '' OR lower(i.human) = lower(sqlc.arg(human)::text))
  AND i.landed_at >= sqlc.arg(since)::timestamptz AND i.landed_at < sqlc.arg(until)::timestamptz
  AND (sqlc.arg(prefix)::text = '' OR EXISTS (
        SELECT 1 FROM path_touch t
        WHERE t.project_id = i.project_id AND t.tx = i.tx AND t.path ~>=~ sqlc.arg(prefix)::text AND t.path ~<~ (left(sqlc.arg(prefix)::text, -1) || '0')))
ORDER BY i.tx DESC
LIMIT sqlc.arg(lim);

-- name: PruneBlameCache :execrows
-- Retira, hasta @lim, la autoría guardada de versiones que ya no son la vigente y se calcularon hace más de una semana: se
-- vuelve a pedir a jig al mirar esa versión.
DELETE FROM blame_cache b WHERE b.project_id = @project_id AND (b.path, b.tx) IN (
    SELECT o.path, o.tx FROM blame_cache o
    WHERE o.project_id = @project_id AND o.computed_at < now() - interval '7 days'
      AND EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = o.project_id AND t.path = o.path AND t.tx > o.tx)
    LIMIT @lim::int);

-- name: TouchesSince :many
-- Lo que tocaron, después de @since y hasta @upto, los archivos de `files` o lo que empiece por algún prefijo de `prefixes`
-- ("" es todo): del @N más viejo al más nuevo, para seguir unas líneas cambio a cambio (cambios_debajo.go).
SELECT t.tx, t.path, t.op FROM path_touch t
WHERE t.project_id = @project_id AND t.tx > @since::bigint AND t.tx <= @upto::bigint
  AND (t.path = ANY(@files::text[]) OR t.path ^@ ANY(@prefixes::text[]))
ORDER BY t.tx, t.path
LIMIT @lim::int;
