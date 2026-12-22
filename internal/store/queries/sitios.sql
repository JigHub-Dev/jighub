-- El sitio web de un proyecto (internal/web/sitios.go, docs/diseno/SITIOS.md).

-- name: GetProjectSite :one
SELECT * FROM project_sites WHERE project_id = $1;

-- name: GetProjectSiteByLabel :one
SELECT * FROM project_sites WHERE label = $1;

-- Encender o cambiar. Con el apagado de la administración puesto no devuelve fila. Quién y cuándo lo encendió solo cambian al
-- pasar de apagado a encendido.
-- name: SaveProjectSite :one
INSERT INTO project_sites (project_id, label, folder, mode, enabled, enabled_by)
VALUES (sqlc.arg(project_id), sqlc.arg(label), sqlc.arg(folder), sqlc.arg(mode), true, sqlc.narg(enabled_by))
ON CONFLICT (project_id) DO UPDATE SET
    label = EXCLUDED.label, folder = EXCLUDED.folder, mode = EXCLUDED.mode, enabled = true, updated_at = now(),
    enabled_by = CASE WHEN project_sites.enabled THEN project_sites.enabled_by ELSE EXCLUDED.enabled_by END,
    enabled_at = CASE WHEN project_sites.enabled THEN project_sites.enabled_at ELSE now() END
WHERE project_sites.blocked_at IS NULL
RETURNING *;

-- Cambiar un sitio que sigue encendido (la API): nunca enciende, así un apagado a la vez no se deshace.
-- name: UpdateProjectSite :one
UPDATE project_sites SET label = sqlc.arg(label), folder = sqlc.arg(folder), mode = sqlc.arg(mode), updated_at = now()
 WHERE project_id = sqlc.arg(project_id) AND enabled AND blocked_at IS NULL
RETURNING *;

-- name: DisableProjectSite :execrows
UPDATE project_sites SET enabled = false, updated_at = now() WHERE project_id = $1 AND enabled;

-- name: BlockProjectSite :execrows
UPDATE project_sites
   SET blocked_at = now(), blocked_by = sqlc.narg(blocked_by), blocked_reason = sqlc.arg(blocked_reason), enabled = false,
       updated_at = now()
 WHERE project_id = sqlc.arg(project_id) AND blocked_at IS NULL;

-- name: UnblockProjectSite :execrows
UPDATE project_sites SET blocked_at = NULL, blocked_by = NULL, blocked_reason = '', updated_at = now()
 WHERE project_id = $1 AND blocked_at IS NOT NULL;

-- Todos los que se han encendido alguna vez, para la pantalla de la administración: apagarlo quien mantiene el proyecto no lo
-- quita de su vista. Primero los encendidos; al final los apagados por la administración.
-- name: ListProjectSites :many
SELECT s.project_id, s.label, s.folder, s.mode, s.enabled, s.enabled_at, s.blocked_at, s.blocked_reason,
       p.slug AS project_slug, o.slug AS org_slug, coalesce(u.handle, '')::text AS enabled_by_handle
  FROM project_sites s
  JOIN projects p ON p.id = s.project_id
  JOIN organizations o ON o.id = p.org_id
  LEFT JOIN users u ON u.id = s.enabled_by
 ORDER BY (s.blocked_at IS NOT NULL), s.enabled DESC, s.enabled_at DESC, s.project_id
 LIMIT sqlc.arg(page_size)::int OFFSET sqlc.arg(skip)::int;

-- ¿Lo cerró una suspensión? La organización entera o ese proyecto (internal/accounts/suspension.go).
-- name: SiteSuspended :one
SELECT EXISTS (SELECT 1 FROM account_suspensions s
  WHERE s.hidden->'closed' @> to_jsonb(sqlc.arg(org_id)::uuid)
     OR jsonb_exists(s.hidden->'projects', sqlc.arg(project_id)::uuid::text))::boolean;
