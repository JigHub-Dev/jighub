-- name: CountScimResources :one
SELECT count(*) FILTER (WHERE kind = 'user' AND active)::int AS active_users,
       count(*) FILTER (WHERE kind = 'user' AND NOT active)::int AS inactive_users,
       count(*) FILTER (WHERE kind = 'group')::int AS groups
FROM scim_resources WHERE org_id = $1;

-- name: CountScimDenied :one
SELECT count(*)::int FROM audit_events
WHERE org_id = $1 AND action LIKE 'scim.%' AND result = 'denied' AND at > now() - interval '30 days';
