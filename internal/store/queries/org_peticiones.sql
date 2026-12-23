-- Peticiones para entrar en una organización (internal/accounts/org_peticiones.go). Una pendiente vale 30 días.

-- name: CreateOrgAccessRequest :one
INSERT INTO org_access_requests (org_id, user_id, note) VALUES (sqlc.arg(org_id), sqlc.arg(user_id), sqlc.arg(note)) RETURNING id;

-- name: ExpireOrgAccessRequests :exec
UPDATE org_access_requests SET status = 'vencida', decided_at = now()
WHERE user_id = sqlc.arg(user_id) AND status = 'pendiente' AND created_at <= now() - interval '30 days';

-- Los topes de la persona cuentan todas las organizaciones (va en mantenimiento).
-- name: CountOrgAccessRequests :one
SELECT (count(*) FILTER (WHERE status = 'pendiente'))::int AS pending,
       (count(*) FILTER (WHERE created_at > now() - interval '24 hours'))::int AS today
FROM org_access_requests WHERE user_id = sqlc.arg(user_id);

-- name: OldestOrgAccessRequestSince :one
SELECT created_at FROM org_access_requests
WHERE user_id = sqlc.arg(user_id) AND created_at > now() - interval '24 hours'
ORDER BY created_at LIMIT 1;

-- name: CountOrgAccessRequestsWaiting :one
SELECT count(*)::int FROM org_access_requests
WHERE org_id = sqlc.arg(org_id) AND status = 'pendiente' AND created_at > now() - interval '30 days';

-- name: GetPendingOrgAccessRequest :one
SELECT id, note, created_at FROM org_access_requests
WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) AND status = 'pendiente' AND created_at > now() - interval '30 days';

-- name: GetOrgAccessRequest :one
SELECT id, user_id FROM org_access_requests
WHERE id = sqlc.arg(id) AND org_id = sqlc.arg(org_id) AND status = 'pendiente' AND created_at > now() - interval '30 days';

-- name: ListOrgAccessRequests :many
SELECT r.id, r.note, r.created_at, u.handle, u.display_name
FROM org_access_requests r JOIN users u ON u.id = r.user_id
WHERE r.org_id = sqlc.arg(org_id) AND r.status = 'pendiente' AND r.created_at > now() - interval '30 days' AND u.deleted_at IS NULL
ORDER BY r.created_at, u.handle LIMIT 200;

-- name: CloseOrgAccessRequest :execrows
UPDATE org_access_requests SET status = sqlc.arg(status), decided_by = sqlc.narg(decided_by), decided_at = now()
WHERE id = sqlc.arg(id) AND org_id = sqlc.arg(org_id) AND status = 'pendiente';

-- name: ListOrgAccessRequestDeciders :many
SELECT u.handle FROM org_members m JOIN users u ON u.id = m.user_id
WHERE m.org_id = sqlc.arg(org_id) AND m.role = 'owner' AND u.kind = 'person' AND u.disabled_at IS NULL AND u.deleted_at IS NULL
ORDER BY u.handle LIMIT 5;

-- Renovar un acceso a proyecto que caduca (internal/accounts/accesos_renovar.go).

-- name: ListAccessRequestRenewals :many
SELECT r.id, l.expires_at::timestamptz AS expires_at
FROM project_access_requests r
JOIN project_roles_live l ON l.project_id = r.project_id AND l.user_id = r.user_id AND l.role = r.role
WHERE r.project_id = sqlc.arg(project_id) AND r.status = 'pendiente' AND l.expires_at IS NOT NULL;

-- name: AcceptRenewalRequest :execrows
-- El dueño alarga la fecha del rol que se pedía renovar.
UPDATE project_access_requests SET status = 'aceptada', decided_by = sqlc.narg(decided_by), decided_at = now()
WHERE project_id = sqlc.arg(project_id) AND user_id = sqlc.arg(user_id) AND role = sqlc.arg(role) AND status = 'pendiente';
