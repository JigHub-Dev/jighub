-- En qué tableros está un issue y con qué valores (docs/TABLEROS.md). Quien llama filtra los tableros que se pueden leer.

-- name: ListIssueBoardItems :many
SELECT i.id AS item_id, i.archived_at, b.number
FROM board_items i JOIN boards b ON b.id = i.board_id
WHERE b.org_id = sqlc.arg(org_id) AND i.project_id = sqlc.arg(project_id)::uuid AND i.issue_number = sqlc.arg(issue_number)::int
ORDER BY b.number;

-- name: ListItemFieldValues :many
SELECT v.item_id, f.name, coalesce(o.name, it.title, v.text_value, v.number_value::text, v.date_value::text, '')::text AS value
FROM board_values v
JOIN board_fields f ON f.id = v.field_id
LEFT JOIN board_options o ON o.id = v.option_id
LEFT JOIN board_iterations it ON it.id = v.iteration_id
WHERE v.item_id = ANY(sqlc.arg(item_ids)::uuid[])
ORDER BY f.position, f.name;
