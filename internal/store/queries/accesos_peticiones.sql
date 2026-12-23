-- Peticiones de acceso a un proyecto (internal/accounts/accesos_peticiones.go). Una pendiente vale 30 días.

-- name: CreateAccessRequest :one
INSERT INTO project_access_requests (project_id, user_id, role, note)
VALUES (sqlc.arg(project_id), sqlc.arg(user_id), sqlc.arg(role), sqlc.arg(note)) RETURNING id;

-- name: ExpireAccessRequests :exec
UPDATE project_access_requests SET status = 'vencida', decided_at = now()
WHERE user_id = sqlc.arg(user_id) AND status = 'pendiente' AND created_at <= now() - interval '30 days';

-- name: CountAccessRequests :one
SELECT (count(*) FILTER (WHERE status = 'pendiente'))::int AS pending,
       (count(*) FILTER (WHERE created_at > now() - interval '24 hours'))::int AS today
FROM project_access_requests WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id);

-- name: OldestAccessRequestSince :one
SELECT created_at FROM project_access_requests
WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) AND created_at > now() - interval '24 hours'
ORDER BY created_at LIMIT 1;

-- name: GetPendingAccessRequest :one
SELECT id, role, note, created_at FROM project_access_requests
WHERE project_id = sqlc.arg(project_id) AND user_id = sqlc.arg(user_id) AND status = 'pendiente' AND created_at > now() - interval '30 days';

-- name: GetAccessRequest :one
SELECT id, user_id, role FROM project_access_requests
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND status = 'pendiente' AND created_at > now() - interval '30 days';

-- name: ListAccessRequests :many
SELECT r.id, r.role, r.note, r.created_at, u.handle, u.display_name
FROM project_access_requests r JOIN users u ON u.id = r.user_id
WHERE r.project_id = sqlc.arg(project_id) AND r.status = 'pendiente' AND r.created_at > now() - interval '30 days'
  AND u.deleted_at IS NULL
ORDER BY r.created_at, u.handle LIMIT 200;

-- name: CloseAccessRequest :execrows
UPDATE project_access_requests SET status = sqlc.arg(status), decided_by = sqlc.narg(decided_by), decided_at = now()
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND status = 'pendiente';

-- name: AcceptAccessRequest :execrows
-- Al recibir un rol, por la petición o porque el dueño lo dio sin más.
UPDATE project_access_requests SET status = 'aceptada', decided_by = sqlc.narg(decided_by), decided_at = now()
WHERE project_id = sqlc.arg(project_id) AND user_id = sqlc.arg(user_id) AND status = 'pendiente';

-- Quién puede decidir una petición, para avisarle: los dueños de la organización y los del proyecto.
-- name: ListAccessRequestDeciders :many
SELECT u.handle FROM users u
WHERE u.kind = 'person' AND u.disabled_at IS NULL AND u.deleted_at IS NULL
  AND (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = sqlc.arg(org_id) AND m.user_id = u.id AND m.role = 'owner')
    OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.user_id = u.id AND r.role = 'owner'))
ORDER BY u.handle LIMIT 5;
