-- Cambios sensibles de una organización que aún no se avisaron a sus dueños (internal/notify/organizacion.go): una fila
-- por hecho y por dueño activo, menos quien lo hizo. De los miembros solo cuentan los cambios que tocan la propiedad.

-- name: ListPendingOrgNotices :many
SELECT a.id, a.at, a.action, a.resource_id, a.detail, o.slug AS org_slug, coalesce(u.handle, '')::text AS actor_handle, m.user_id
FROM audit_events a
JOIN organizations o ON o.id = a.org_id
JOIN org_members m ON m.org_id = a.org_id AND m.role = 'owner'
JOIN users w ON w.id = m.user_id AND w.kind = 'person' AND w.disabled_at IS NULL
LEFT JOIN users u ON u.id = a.actor_id
WHERE a.action = ANY(sqlc.arg(actions)::text[]) AND a.result = 'ok' AND a.at > now() - interval '1 day'
  AND m.user_id IS DISTINCT FROM a.actor_id
  AND (a.action NOT IN ('org.member.added', 'org.member.role')
       OR a.detail->>'rol' = 'owner' OR a.detail->>'propuesto' = 'owner'
       OR (a.detail->>'antes' = 'owner') IS DISTINCT FROM (a.detail->>'después' = 'owner'))
  AND NOT EXISTS (SELECT 1 FROM events e WHERE e.dedupe_key = 'orgsec:' || a.id::text || ':' || m.user_id::text)
ORDER BY a.at, a.id, m.user_id
LIMIT sqlc.arg(max_rows);
