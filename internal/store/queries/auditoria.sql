-- Búsqueda de la auditoría. Todo filtra por rango de `at` para que Postgres pode las particiones mensuales.

-- name: SearchAudit :many
SELECT a.id, a.at, a.org_id, a.actor_id, a.actor_kind, a.on_behalf_of, a.action, a.resource_kind, a.resource_id, a.result, a.ip, a.token_id, a.detail,
       coalesce(u.handle, '')::text AS actor_handle,
       coalesce(o.slug, '')::text AS org_slug
FROM audit_events a
LEFT JOIN users u ON u.id = a.actor_id
LEFT JOIN organizations o ON o.id = a.org_id
WHERE a.at >= @since::timestamptz AND a.at < @until::timestamptz
  AND a.id < @before::bigint
  AND (sqlc.narg(org_id)::uuid IS NULL OR a.org_id = sqlc.narg(org_id)::uuid)
  AND (sqlc.narg(actor)::text IS NULL OR u.handle = sqlc.narg(actor)::text)
  AND (sqlc.narg(action)::text IS NULL OR a.action = sqlc.narg(action)::text)
  AND (sqlc.narg(result)::text IS NULL OR a.result = sqlc.narg(result)::text)
  AND (sqlc.narg(resource_kind)::text IS NULL OR a.resource_kind = sqlc.narg(resource_kind)::text)
  AND (sqlc.narg(resource_id)::text IS NULL OR a.resource_id = sqlc.narg(resource_id)::text)
  AND (sqlc.narg(q)::text IS NULL
       OR strpos(lower(a.resource_kind || ' ' || a.resource_id), lower(sqlc.narg(q)::text)) > 0
       OR strpos(lower(a.detail::text), lower(sqlc.narg(q)::text)) > 0)
ORDER BY a.id DESC
LIMIT @lim::int;

-- name: CountAuditCapped :one
SELECT count(*)::int FROM (
    SELECT 1
    FROM audit_events a
    LEFT JOIN users u ON u.id = a.actor_id
    WHERE a.at >= @since::timestamptz AND a.at < @until::timestamptz
      AND a.id < @before::bigint
      AND (sqlc.narg(org_id)::uuid IS NULL OR a.org_id = sqlc.narg(org_id)::uuid)
      AND (sqlc.narg(actor)::text IS NULL OR u.handle = sqlc.narg(actor)::text)
      AND (sqlc.narg(action)::text IS NULL OR a.action = sqlc.narg(action)::text)
      AND (sqlc.narg(result)::text IS NULL OR a.result = sqlc.narg(result)::text)
      AND (sqlc.narg(resource_kind)::text IS NULL OR a.resource_kind = sqlc.narg(resource_kind)::text)
      AND (sqlc.narg(resource_id)::text IS NULL OR a.resource_id = sqlc.narg(resource_id)::text)
      AND (sqlc.narg(q)::text IS NULL
           OR strpos(lower(a.resource_kind || ' ' || a.resource_id), lower(sqlc.narg(q)::text)) > 0
           OR strpos(lower(a.detail::text), lower(sqlc.narg(q)::text)) > 0)
    LIMIT @cap::int
) x;

-- name: AuditHighWater :one
SELECT coalesce(max(id), 0)::bigint FROM audit_events;
