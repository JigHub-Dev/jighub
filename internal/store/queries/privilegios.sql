-- Privilegios de los miembros de una organización (internal/web/ayuda/reglas.md).

-- name: GetOrgMemberPrivileges :one
SELECT * FROM org_member_privileges WHERE org_id = $1;

-- name: UpsertOrgMemberPrivileges :one
INSERT INTO org_member_privileges (org_id, owners_create_projects, owners_create_teams, max_visibility, base_role, owners_invite_outside, updated_by)
VALUES (sqlc.arg(org_id), sqlc.arg(owners_create_projects), sqlc.arg(owners_create_teams), sqlc.arg(max_visibility), sqlc.arg(base_role), sqlc.arg(owners_invite_outside), sqlc.arg(updated_by))
ON CONFLICT (org_id) DO UPDATE SET
    owners_create_projects = EXCLUDED.owners_create_projects,
    owners_create_teams = EXCLUDED.owners_create_teams,
    max_visibility = EXCLUDED.max_visibility,
    base_role = EXCLUDED.base_role,
    owners_invite_outside = EXCLUDED.owners_invite_outside,
    updated_by = EXCLUDED.updated_by,
    updated_at = now()
RETURNING *;
