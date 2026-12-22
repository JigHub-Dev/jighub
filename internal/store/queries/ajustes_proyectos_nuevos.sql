-- name: GetOrgNewProjectSettings :one
SELECT * FROM org_new_project_settings WHERE org_id = $1;

-- name: UpsertOrgNewProjectSettings :one
INSERT INTO org_new_project_settings (org_id, visibility, labels, updated_by, issues_off, wiki_off, discussions_off)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (org_id) DO UPDATE
    SET visibility = EXCLUDED.visibility, labels = EXCLUDED.labels, updated_by = EXCLUDED.updated_by, updated_at = now(),
        issues_off = EXCLUDED.issues_off, wiki_off = EXCLUDED.wiki_off, discussions_off = EXCLUDED.discussions_off
RETURNING *;

-- name: ProjectHasOwnLabels :one
SELECT EXISTS (SELECT 1 FROM project_own_labels WHERE project_id = $1);

-- name: UpsertProjectLabel :one
-- La etiqueta que trae una plantilla gana a la homónima del juego por omisión de la organización.
INSERT INTO labels (org_id, project_id, name, color, description) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (project_id, lower(name)) WHERE project_id IS NOT NULL
DO UPDATE SET name = EXCLUDED.name, color = EXCLUDED.color, description = EXCLUDED.description
RETURNING *;

-- name: RecolorProjectLabel :exec
UPDATE labels SET color = sqlc.arg(color), description = sqlc.arg(description)
WHERE project_id = sqlc.arg(project_id)::uuid AND lower(name) = lower(sqlc.arg(name)::text);
