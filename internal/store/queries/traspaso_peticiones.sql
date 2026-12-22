-- Traspaso con aceptación (internal/accounts/traspaso_peticiones.go). Cruzan la organización de origen y la de destino: las
-- que leen o escriben de las dos van en mantenimiento y filtran por sus ids.

-- El freno de quien pide, hasta el final de la transacción: dos peticiones a la vez no se cuentan sin verse.
-- name: LockTransferRequester :exec
SELECT pg_advisory_xact_lock(hashtextextended('jighub:traspasos:' || current_schema() || ':' || sqlc.arg(user_id)::uuid::text, 0));

-- name: ListTransferRequestsSent :many
SELECT created_at, dest_org_id FROM project_transfer_requests
WHERE requested_by = sqlc.arg(user_id)::uuid AND created_at > sqlc.arg(since) ORDER BY created_at;

-- Las de quien la organización tiene bloqueado no ocupan sitio: no las ve nadie allí.
-- name: CountPendingTransferRequests :one
SELECT count(*)::int FROM project_transfer_requests r
WHERE r.dest_org_id = sqlc.arg(dest_org_id) AND r.outcome IS NULL AND r.expires_at > now()
  AND NOT EXISTS (SELECT 1 FROM org_blocks ob WHERE ob.org_id = r.dest_org_id AND ob.user_id = r.requested_by);

-- name: RecentlyRejectedTransfer :one
SELECT EXISTS (SELECT 1 FROM project_transfer_requests
 WHERE dest_org_id = sqlc.arg(dest_org_id) AND (org_id = sqlc.arg(origin) OR requested_by = sqlc.arg(user_id)::uuid)
   AND outcome = 'rejected' AND closed_at > sqlc.arg(since));

-- name: CreateTransferRequest :one
INSERT INTO project_transfer_requests (org_id, project_id, dest_org_id, requested_by, expires_at)
VALUES (sqlc.arg(org_id), sqlc.arg(project_id)::uuid, sqlc.arg(dest_org_id), sqlc.arg(requested_by)::uuid, sqlc.arg(expires_at))
RETURNING *;

-- Las vencidas dejan sitio a una nueva.
-- name: ExpireTransferRequests :exec
UPDATE project_transfer_requests SET outcome = 'expired', closed_at = now()
WHERE project_id = sqlc.arg(project_id)::uuid AND outcome IS NULL AND expires_at <= now();

-- Una pendiente y sin vencer, por su identificador y su destino.
-- name: GetTransferRequest :one
SELECT * FROM project_transfer_requests WHERE id = $1 AND dest_org_id = $2 AND outcome IS NULL AND expires_at > now();

-- La pendiente de un proyecto, para quien la puede anular.
-- name: GetProjectTransferRequest :one
SELECT r.id, r.dest_org_id, r.expires_at, o.slug AS dest_slug, coalesce(u.handle, '')::text AS requested_by
FROM project_transfer_requests r
JOIN organizations o ON o.id = r.dest_org_id
LEFT JOIN users u ON u.id = r.requested_by
WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.org_id = sqlc.arg(org_id) AND r.outcome IS NULL AND r.expires_at > now();

-- name: CloseTransferRequest :execrows
UPDATE project_transfer_requests SET outcome = sqlc.arg(outcome)::text, closed_at = now() WHERE id = sqlc.arg(id) AND outcome IS NULL;

-- Traspasado el proyecto, lo que hubiera pendiente sobre él ya no vale.
-- name: CloseProjectTransferRequests :exec
UPDATE project_transfer_requests SET outcome = 'cancelled', closed_at = now()
WHERE project_id = sqlc.arg(project_id)::uuid AND outcome IS NULL;

-- Las que una persona puede contestar: a su espacio y a las organizaciones de las que es dueña. Solo nombres: antes de
-- aceptar no ve nada más del proyecto. Con un bloqueo de por medio no le llega, y quien la mandó no lo nota.
-- name: ListIncomingTransferRequests :many
SELECT r.id, r.expires_at, d.slug AS dest_slug, o.slug AS origin_slug, p.slug AS project_slug, u.handle AS requested_by
FROM org_members m
JOIN project_transfer_requests r ON r.dest_org_id = m.org_id
JOIN organizations d ON d.id = r.dest_org_id
JOIN organizations o ON o.id = r.org_id
JOIN projects p ON p.id = r.project_id AND p.org_id = r.org_id
JOIN users u ON u.id = r.requested_by AND u.disabled_at IS NULL AND u.deleted_at IS NULL
WHERE m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner' AND r.outcome IS NULL AND r.expires_at > now()
  AND NOT EXISTS (SELECT 1 FROM org_origins g WHERE g.organization_id = r.dest_org_id AND g.personal AND g.created_by <> m.user_id)
  AND NOT EXISTS (SELECT 1 FROM org_blocks ob WHERE ob.org_id = r.dest_org_id AND ob.user_id = r.requested_by)
  AND NOT EXISTS (SELECT 1 FROM user_blocks ub WHERE (ub.blocker_id = m.user_id AND ub.blocked_id = r.requested_by)
                  OR (ub.blocker_id = r.requested_by AND ub.blocked_id = m.user_id))
ORDER BY r.created_at DESC
LIMIT 50;

-- El aviso de una petición contestada o anulada deja de estar pendiente para las dueñas del destino.
-- name: ResolveTransferRequestNotices :exec
UPDATE notifications AS n SET state = 'hecha', done_at = now()
WHERE n.user_id IN (SELECT m.user_id FROM org_members m WHERE m.org_id = sqlc.arg(org_id) AND m.role = 'owner')
  AND n.kind = sqlc.arg(kind) AND n.subject = sqlc.arg(subject) AND n.state <> 'hecha';
