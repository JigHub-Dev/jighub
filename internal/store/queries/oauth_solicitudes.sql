-- Solicitudes de aprobación de aplicaciones de terceros (internal/oauthsrv/solicitudes.go).

-- name: CreateOAuthOrgRequest :execrows
INSERT INTO oauth_org_requests (org_id, app_id, user_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: ListOAuthOrgRequestedByUser :many
SELECT org_id FROM oauth_org_requests WHERE user_id = $1 AND app_id = $2;

-- name: ListOAuthOrgRequests :many
-- Una fila por aplicación, con quienes la pidieron.
SELECT a.id AS app_id, a.name, a.client_id, a.dynamic,
       coalesce((SELECT ow.is_instance_admin FROM users ow WHERE ow.id = a.owner_user_id), false)::bool AS official,
       string_agg('@' || u.handle, ', ' ORDER BY r.requested_at)::text AS askers, min(r.requested_at)::timestamptz AS first_at
FROM oauth_org_requests r
JOIN oauth_apps a ON a.id = r.app_id
JOIN users u ON u.id = r.user_id
WHERE r.org_id = $1
GROUP BY a.id
ORDER BY first_at;

-- name: DeleteOAuthOrgRequests :execrows
DELETE FROM oauth_org_requests WHERE org_id = $1 AND app_id = $2;
