-- La historia con zoom (internal/zoom). Quién puede ver el proyecto lo decide quien llama.

-- name: ZoomCambios :many
-- Los cambios de (after_tx, tx], del más antiguo al más nuevo.
SELECT tx, agent, human, motive, task, landed_at FROM trunk_index
WHERE project_id = sqlc.arg(project_id) AND tx > sqlc.arg(after_tx)::bigint AND tx <= sqlc.arg(tx)::bigint
ORDER BY tx;

-- name: ZoomRutas :many
-- Lo que tocó cada cambio de (after_tx, tx].
SELECT tx, path FROM path_touch
WHERE project_id = sqlc.arg(project_id) AND tx > sqlc.arg(after_tx)::bigint AND tx <= sqlc.arg(tx)::bigint
ORDER BY tx;

-- name: ZoomTxConIssue :many
-- Los @N que nombran algún issue: solo a ellos se les busca pedido.
SELECT DISTINCT tx FROM issue_land_links WHERE project_id = sqlc.arg(project_id) AND tx <= sqlc.arg(tx)::bigint ORDER BY tx;

-- name: ZoomTitulos :many
-- Los títulos de capítulo del proyecto, con quién los escribió.
SELECT t.first_tx, t.last_tx, t.closed, t.first_landed_at, t.title_es, t.title_en, t.by_person, t.version, t.updated_at,
       COALESCE(u.handle, '') AS writer
FROM chapter_titles t LEFT JOIN users u ON u.id = t.written_by
WHERE t.project_id = sqlc.arg(project_id)
ORDER BY t.first_tx;

-- name: SetChapterTitle :execrows
-- Escribe o cambia el título de un capítulo. No toca nada (0 filas) si es de una persona y quien escribe no lo es, o si se
-- dijo qué versión se había visto y ya es otra. Una fila de una historia que se reescribió (otro first_landed_at) se pisa.
-- Repetir lo mismo no sube la versión.
INSERT INTO chapter_titles (project_id, first_tx, last_tx, closed, first_landed_at, title_es, title_en, written_by, by_person)
VALUES (sqlc.arg(project_id), sqlc.arg(first_tx), sqlc.arg(last_tx), sqlc.arg(closed), sqlc.arg(first_landed_at),
        sqlc.arg(title_es), sqlc.arg(title_en), sqlc.narg(written_by), sqlc.arg(by_person))
ON CONFLICT (project_id, first_tx) DO UPDATE SET
    last_tx = EXCLUDED.last_tx, closed = EXCLUDED.closed, first_landed_at = EXCLUDED.first_landed_at,
    title_es = EXCLUDED.title_es, title_en = EXCLUDED.title_en, written_by = EXCLUDED.written_by,
    by_person = EXCLUDED.by_person,
    version = chapter_titles.version + CASE WHEN (chapter_titles.title_es, chapter_titles.title_en, chapter_titles.last_tx, chapter_titles.closed, chapter_titles.by_person)
        = (EXCLUDED.title_es, EXCLUDED.title_en, EXCLUDED.last_tx, EXCLUDED.closed, EXCLUDED.by_person) THEN 0 ELSE 1 END,
    updated_at = now()
WHERE chapter_titles.first_landed_at <> EXCLUDED.first_landed_at
   OR ((EXCLUDED.by_person OR NOT chapter_titles.by_person)
       AND (sqlc.narg(seen)::integer IS NULL OR chapter_titles.version = sqlc.narg(seen)::integer));

-- name: DeleteChapterTitle :execrows
-- Un agente quita un título que no es de una persona; la persona lo quita dejándolo vacío (SetChapterTitle).
DELETE FROM chapter_titles
WHERE project_id = sqlc.arg(project_id) AND first_tx = sqlc.arg(first_tx) AND NOT by_person
  AND (sqlc.narg(seen)::integer IS NULL OR version = sqlc.narg(seen)::integer);
