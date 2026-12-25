-- Consultas de la paleta ⌘K (internal/web/paleta.go). Todas se limitan a los proyectos que quien mira puede leer: quien llama
-- pasa esos ids. Los patrones van en minúsculas y sin acentos, como translate() deja el texto.

-- name: PaletteIndexState :many
-- Hasta qué @N está indexado cada proyecto y cuándo entró su último cambio.
SELECT s.project_id, s.indexed_tip, s.touch_tip,
       COALESCE((SELECT t.landed_at FROM trunk_index t WHERE t.project_id = s.project_id ORDER BY t.tx DESC LIMIT 1), s.refreshed_at)::timestamptz AS last_at
FROM trunk_index_state s
WHERE s.project_id = ANY(sqlc.arg(project_ids)::uuid[]);

-- name: PaletteIssues :many
SELECT project_id, number, title, state FROM issues
WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[])
  AND project_id NOT IN (SELECT x.id FROM projects x WHERE x.issues_off)
  AND (sqlc.arg(number)::integer = 0 OR number = sqlc.arg(number)::integer)
  AND translate(lower(title), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE ALL(sqlc.arg(patterns)::text[])
ORDER BY (state = 'open') DESC, updated_at DESC
LIMIT sqlc.arg(max_rows);

-- name: PaletteChangesAt :many
-- El @N escrito, en cada proyecto que lo tiene.
SELECT project_id, tx, agent, motive, landed_at FROM trunk_index
WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND tx = sqlc.arg(tx)::bigint
ORDER BY landed_at DESC
LIMIT sqlc.arg(max_rows);

-- name: PaletteRecentChanges :many
-- Cambios de un proyecto posteriores a @after_tx que casan con lo escrito. El tope de abajo lo pone la paleta: con cada tecla no
-- se recorre la historia entera. El orden por tx recorre la clave primaria desde la punta y para en el tope.
SELECT project_id, tx, agent, motive, landed_at FROM trunk_index
WHERE project_id = sqlc.arg(project_id)::uuid AND tx > sqlc.arg(after_tx)::bigint
  AND translate(lower(CASE WHEN declared_at IS NOT NULL AND motive = 'motivo no publicado' THEN '' ELSE motive END || ' ' || agent || ' ' || task), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE ALL(sqlc.arg(patterns)::text[])
ORDER BY tx DESC
LIMIT sqlc.arg(max_rows);

-- name: PaletteUsers :many
-- Candidatos: quién de ellos se puede ver lo decide community.CanSeeProfile.
SELECT * FROM users
WHERE disabled_at IS NULL AND quarantined_at IS NULL
  AND (lower(handle) LIKE sqlc.arg(pattern)::text
       OR translate(lower(display_name), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE sqlc.arg(pattern)::text)
ORDER BY (lower(handle) = sqlc.arg(exact)::text) DESC, (lower(handle) LIKE sqlc.arg(prefix)::text) DESC, handle
LIMIT sqlc.arg(max_rows);
