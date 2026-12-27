-- name: ListProjectAutolinks :many
SELECT id, prefix, url_template FROM project_autolinks WHERE project_id = $1 ORDER BY prefix COLLATE "C";

-- name: InsertProjectAutolink :one
INSERT INTO project_autolinks (project_id, prefix, url_template, created_by) VALUES ($1, $2, $3, $4)
RETURNING id, prefix, url_template;

-- name: DeleteProjectAutolink :one
DELETE FROM project_autolinks WHERE project_id = $1 AND id = $2 RETURNING prefix, url_template;

-- name: UpdateProjectAutolink :one
UPDATE project_autolinks SET prefix = $3, url_template = $4 WHERE project_id = $1 AND id = $2
RETURNING id, prefix, url_template;

-- name: ListOrgAutolinks :many
SELECT id, prefix, url_template FROM org_autolinks WHERE org_id = $1 ORDER BY prefix COLLATE "C";

-- Las de la organización en la que está hoy el proyecto: tras un traspaso, las de la nueva.
-- name: ListOrgAutolinksOfProject :many
SELECT o.prefix, o.url_template FROM org_autolinks o JOIN projects p ON p.org_id = o.org_id
WHERE p.id = $1 ORDER BY o.prefix COLLATE "C";

-- name: ListProjectAutolinksAmong :many
-- ListProjectAutolinks para una lista que junta varios proyectos.
SELECT project_id, prefix, url_template FROM project_autolinks WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[])
ORDER BY project_id, prefix COLLATE "C";

-- name: ListOrgAutolinksAmong :many
-- ListOrgAutolinksOfProject para varios proyectos.
SELECT p.id AS project_id, o.prefix, o.url_template FROM org_autolinks o JOIN projects p ON p.org_id = o.org_id
WHERE p.id = ANY(sqlc.arg(project_ids)::uuid[]) ORDER BY p.id, o.prefix COLLATE "C";

-- name: InsertOrgAutolink :one
INSERT INTO org_autolinks (org_id, prefix, url_template, created_by) VALUES ($1, $2, $3, $4)
RETURNING id, prefix, url_template;

-- name: UpdateOrgAutolink :one
UPDATE org_autolinks SET prefix = $3, url_template = $4 WHERE org_id = $1 AND id = $2
RETURNING id, prefix, url_template;

-- name: DeleteOrgAutolink :one
DELETE FROM org_autolinks WHERE org_id = $1 AND id = $2 RETURNING prefix, url_template;
