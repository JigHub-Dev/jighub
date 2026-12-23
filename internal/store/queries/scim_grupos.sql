-- Altas de grupo SCIM que van por tandas. En las filas 'group' de scim_resources, `active` falso dice que el alta no terminó.

-- El grupo que dejó a medias esa misma alta (nombre y externalId).
-- name: ScimUnfinishedGroup :one
SELECT t.id FROM scim_resources r JOIN teams t ON t.id = r.team_id AND t.org_id = r.org_id
WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.kind = 'group' AND NOT r.active
  AND lower(t.name) = lower(sqlc.arg(name)::text) AND coalesce(r.external_id, '') = sqlc.arg(external_id)::text
LIMIT 1;

-- name: ScimSetGroupComplete :exec
UPDATE scim_resources SET active = sqlc.arg(complete)::boolean, updated_at = now()
WHERE org_id = sqlc.arg(org_id)::uuid AND kind = 'group' AND team_id = sqlc.arg(team_id)::uuid;
