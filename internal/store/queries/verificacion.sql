-- La última vez que alguien hizo algo sobre un proyecto (por ejemplo, cancelar la corrida del verificador), y quién.
-- name: LastProjectAction :one
SELECT a.at, coalesce(nullif(u.display_name, ''), u.handle, '')::text AS who
FROM audit_events a LEFT JOIN users u ON u.id = a.actor_id
WHERE a.resource_kind = 'project' AND a.resource_id = $1 AND a.action = $2 AND a.at > $3
ORDER BY a.id DESC LIMIT 1;
