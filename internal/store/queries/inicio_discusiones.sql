-- Lo que el inicio del proyecto enseña de las discusiones: fijadas y anuncios recientes. Las ocultas (por quien modera o por
-- la suspensión de su cuenta) no salen para nadie, tampoco para quien modera.

-- name: ListHomePinnedDiscussions :many
SELECT number, title, created_at FROM discussions
WHERE project_id = sqlc.arg(project_id) AND pinned AND NOT hidden
ORDER BY last_activity_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- last_activity_at nunca es anterior a created_at: la condición repetida deja recorrer discussions_category_idx solo en el
-- tramo reciente.
-- name: ListHomeAnnouncements :many
SELECT d.number, d.title, d.created_at
FROM discussion_categories c JOIN discussions d ON d.category_id = c.id
WHERE c.project_id = sqlc.arg(project_id) AND c.kind = 'anuncio' AND d.project_id = c.project_id AND NOT d.hidden
  AND d.last_activity_at >= sqlc.arg(since)::timestamptz AND d.created_at >= sqlc.arg(since)::timestamptz
ORDER BY d.created_at DESC
LIMIT sqlc.arg(max_rows)::int;
