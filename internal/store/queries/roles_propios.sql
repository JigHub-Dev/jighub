-- Roles propios de una organización (docs/diseno/roles-propios.md). Un rol propio solo cuenta mientras la fila del acceso no
-- haya vencido y su rol sea el de la base: project_roles_live da la columna ya nula en cuanto vence el plazo principal.

-- name: CustomPermissionsOfUserOnProject :many
-- Lo que la cuenta recibe en el proyecto de roles propios, por acceso directo o por sus equipos.
SELECT DISTINCT unnest(c.permissions)::text AS permission
FROM project_roles_live v
JOIN org_custom_roles c ON c.id = v.custom_role_id AND c.org_id = v.org_id AND c.base_role = v.role
WHERE v.project_id = sqlc.arg(project)::uuid
  AND (v.user_id = sqlc.arg(member)::uuid
       OR v.team_id IN (SELECT tm.team_id FROM team_reach tm WHERE tm.user_id = sqlc.arg(member)::uuid));

-- name: CustomPermissionsOfTeam :many
-- Lo que recibe de roles propios quien entra al equipo: lo suyo y lo que hereda de sus antepasados.
SELECT DISTINCT v.project_id, unnest(c.permissions)::text AS permission
FROM team_lineage l
JOIN project_roles_live v ON v.team_id = l.ancestor_id
JOIN org_custom_roles c ON c.id = v.custom_role_id AND c.org_id = v.org_id AND c.base_role = v.role
WHERE l.team_id = sqlc.arg(team_id)::uuid;

-- name: CreateCustomRole :one
INSERT INTO org_custom_roles (org_id, name, base_role, permissions, created_by)
VALUES (sqlc.arg(org_id), sqlc.arg(name), sqlc.arg(base_role), sqlc.arg(permissions)::text[], sqlc.narg(created_by))
RETURNING *;

-- name: UpdateCustomRole :one
UPDATE org_custom_roles SET name = sqlc.arg(name), permissions = sqlc.arg(permissions)::text[], updated_at = now()
WHERE id = sqlc.arg(id) AND org_id = sqlc.arg(org_id) RETURNING *;

-- name: DeleteCustomRole :execrows
DELETE FROM org_custom_roles WHERE id = sqlc.arg(id) AND org_id = sqlc.arg(org_id);

-- name: GetCustomRole :one
SELECT * FROM org_custom_roles WHERE id = sqlc.arg(id) AND org_id = sqlc.arg(org_id);

-- name: ListCustomRoles :many
SELECT c.id, c.org_id, c.name, c.base_role, c.permissions, c.created_at,
       (SELECT count(*) FROM project_roles pr WHERE pr.custom_role_id = c.id)::int AS holders
FROM org_custom_roles c WHERE c.org_id = sqlc.arg(org_id) ORDER BY lower(c.name);

-- name: ListCustomRoleProjects :many
SELECT DISTINCT project_id FROM project_roles WHERE custom_role_id = sqlc.arg(id)::uuid AND org_id = sqlc.arg(org_id)::uuid;

-- name: ListProjectCustomRoles :many
-- Qué accesos del proyecto tienen hoy un rol propio, para enseñarlo junto a cada uno.
SELECT v.id AS access_id, c.id AS role_id, c.name, c.permissions
FROM project_roles_live v
JOIN org_custom_roles c ON c.id = v.custom_role_id AND c.org_id = v.org_id AND c.base_role = v.role
WHERE v.project_id = sqlc.arg(project)::uuid;

-- name: SetProjectUserCustomRole :exec
UPDATE project_roles SET custom_role_id = sqlc.narg(custom_role_id)::uuid
WHERE project_id = sqlc.arg(project)::uuid AND user_id = sqlc.arg(member)::uuid
  AND custom_role_id IS DISTINCT FROM sqlc.narg(custom_role_id)::uuid;

-- name: SetProjectTeamCustomRole :exec
UPDATE project_roles SET custom_role_id = sqlc.narg(custom_role_id)::uuid
WHERE project_id = sqlc.arg(project)::uuid AND team_id = sqlc.arg(team_id)::uuid
  AND custom_role_id IS DISTINCT FROM sqlc.narg(custom_role_id)::uuid;
