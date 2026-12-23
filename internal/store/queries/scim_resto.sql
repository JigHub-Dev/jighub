-- Lo que falta por meter de un alta de grupo SCIM que va por tandas (scim_group_rest).

-- name: ScimSaveGroupRest :exec
INSERT INTO scim_group_rest (team_id, org_id, token_id, pending)
VALUES (sqlc.arg(team_id), sqlc.arg(org_id), sqlc.arg(token_id), sqlc.arg(pending)::uuid[])
ON CONFLICT (team_id) DO UPDATE SET token_id = EXCLUDED.token_id, pending = EXCLUDED.pending, created_at = now();

-- name: ScimDeleteGroupRest :exec
DELETE FROM scim_group_rest WHERE org_id = sqlc.arg(org_id) AND team_id = sqlc.arg(team_id);

-- name: ScimDropFromGroupRest :exec
UPDATE scim_group_rest r SET pending = ARRAY(SELECT l.id FROM unnest(r.pending) AS l(id) WHERE l.id <> ALL (sqlc.arg(ids)::uuid[]))::uuid[]
WHERE r.org_id = sqlc.arg(org_id) AND r.team_id = sqlc.arg(team_id);

-- name: ScimDeleteEmptyGroupRest :exec
DELETE FROM scim_group_rest WHERE org_id = sqlc.arg(org_id) AND team_id = sqlc.arg(team_id) AND cardinality(pending) = 0;

-- El token que pidió el alta, con lo que falta.
-- name: ScimGroupRest :one
SELECT r.token_id, r.pending, t.name AS token_name, t.created_by
FROM scim_group_rest r JOIN scim_tokens t ON t.id = r.token_id AND t.org_id = r.org_id
WHERE r.org_id = sqlc.arg(org_id) AND r.team_id = sqlc.arg(team_id);

-- name: ScimGroupRestsBefore :many
SELECT org_id, team_id FROM scim_group_rest WHERE created_at < sqlc.arg(before) ORDER BY created_at LIMIT sqlc.arg(lim);
