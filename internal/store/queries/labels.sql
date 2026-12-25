-- name: ListOrgLabels :many
SELECT * FROM labels WHERE org_id = $1 AND project_id IS NULL ORDER BY lower(name);

-- name: ListProjectLabels :many
SELECT * FROM labels WHERE project_id = $1 ORDER BY lower(name);

-- name: GetLabel :one
SELECT * FROM labels WHERE id = $1;

-- name: CreateLabel :one
INSERT INTO labels (org_id, project_id, name, color, description) VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- name: UpdateLabel :one
UPDATE labels SET name = $2, color = $3, description = $4 WHERE id = $1 RETURNING *;

-- name: DeleteLabel :exec
DELETE FROM labels WHERE id = $1;

-- name: ApplyLabel :execrows
INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING;

-- name: RemoveLabel :execrows
DELETE FROM label_applications WHERE label_id = $1 AND project_id = $2 AND subject_kind = $3 AND subject_key = $4;

-- name: LabelsForSubjects :many
SELECT a.subject_key, l.id, l.org_id, l.project_id, l.name, l.color, l.description, l.created_at
FROM label_applications a JOIN labels l ON l.id = a.label_id
WHERE a.project_id = $1 AND a.subject_kind = $2 AND a.subject_key = ANY($3::text[])
ORDER BY lower(l.name), l.id;

-- name: SubjectKeysWithLabels :many
SELECT subject_key FROM label_applications
WHERE project_id = $1 AND subject_kind = $2 AND label_id = ANY($3::uuid[])
GROUP BY subject_key HAVING count(DISTINCT label_id) >= $4::int;

-- name: LabelUsage :many
-- Las discusiones ocultas no cuentan: el número lo ve quien no puede verlas.
SELECT a.label_id, count(*)::bigint AS n FROM label_applications a WHERE a.project_id = $1
  AND NOT (a.subject_kind = 'discussion' AND EXISTS (SELECT 1 FROM discussions d WHERE d.project_id = a.project_id AND d.number::text = a.subject_key AND d.hidden))
  AND jighub_asunto_abierto(a.project_id, a.subject_kind) -- ni lo de una sección apagada
GROUP BY a.label_id;

-- La marca y el juego entran en la misma sentencia: o quedan los dos o ninguno.
-- name: SeedOrgLabels :exec
WITH marked AS (
    INSERT INTO labels_seeded (org_id) VALUES (sqlc.arg(org_id)) ON CONFLICT DO NOTHING RETURNING org_id
)
INSERT INTO labels (org_id, name, color, description)
SELECT marked.org_id, unnest(sqlc.arg(names)::text[]), unnest(sqlc.arg(colors)::text[]), unnest(sqlc.arg(descriptions)::text[])
FROM marked
ON CONFLICT DO NOTHING;
