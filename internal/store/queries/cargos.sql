-- name: ListMemberDuties :many
SELECT duty FROM org_duties WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) ORDER BY duty;

-- name: ListOrgDuties :many
SELECT d.duty, d.user_id, u.handle, u.display_name FROM org_duties d JOIN users u ON u.id = d.user_id
WHERE d.org_id = sqlc.arg(org_id) AND u.disabled_at IS NULL ORDER BY d.duty, u.handle;

-- name: InsertOrgDuty :execrows
INSERT INTO org_duties (org_id, user_id, duty, granted_by)
VALUES (sqlc.arg(org_id), sqlc.arg(user_id), sqlc.arg(duty), sqlc.arg(granted_by))
ON CONFLICT DO NOTHING;

-- name: DeleteOrgDuty :execrows
DELETE FROM org_duties WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) AND duty = sqlc.arg(duty);
