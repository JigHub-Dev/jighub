-- name: ListSSOGroupRules :many
SELECT r.id, r.group_value, r.role, r.team_id, t.slug AS team_slug, t.name AS team_name
FROM sso_group_rules r LEFT JOIN teams t ON t.id = r.team_id
WHERE r.org_id = $1 ORDER BY r.group_value, t.name, r.id;

-- name: CountSSOGroupRules :one
SELECT count(*)::int FROM sso_group_rules WHERE org_id = $1;

-- name: CreateSSOGroupRule :exec
INSERT INTO sso_group_rules (org_id, connection_id, group_value, role, team_id, created_by)
VALUES (sqlc.arg(org_id), sqlc.arg(connection_id), sqlc.arg(group_value), sqlc.narg(role), sqlc.narg(team_id), sqlc.narg(created_by));

-- name: DeleteSSOGroupRule :one
DELETE FROM sso_group_rules WHERE id = $1 AND org_id = $2 RETURNING group_value;

-- Las reglas de la conexión que tocan a alguien con estos grupos.
-- name: MatchSSOGroupRules :many
SELECT r.role, r.team_id, t.slug AS team_slug
FROM sso_group_rules r LEFT JOIN teams t ON t.id = r.team_id AND t.org_id = r.org_id
WHERE r.org_id = sqlc.arg(org_id) AND r.connection_id = sqlc.arg(connection_id) AND r.group_value = ANY(sqlc.arg(groups)::text[])
ORDER BY r.id;

-- El equipo y sus subequipos que llena una regla de grupo: quien entre por ahí hereda lo de arriba.
-- name: CountSSORuleTeamsUnder :one
SELECT count(*)::int FROM team_lineage l
JOIN sso_group_rules r ON r.org_id = l.org_id AND r.team_id = l.team_id
WHERE l.ancestor_id = sqlc.arg(team_id)::uuid;

-- name: SetSSOGroupsAttr :exec
UPDATE sso_connections SET groups_attr = sqlc.arg(groups_attr), updated_at = now() WHERE id = sqlc.arg(id);
