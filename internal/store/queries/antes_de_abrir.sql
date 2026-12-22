-- name: AddTermsAcceptance :exec
INSERT INTO terms_acceptances (user_id, version, via, ip) VALUES ($1, $2, $3, $4) ON CONFLICT (user_id, version) DO NOTHING;

-- name: HasTermsAcceptance :one
SELECT EXISTS (SELECT 1 FROM terms_acceptances WHERE user_id = $1 AND version = $2)::boolean;

-- name: GetSuspension :one
SELECT * FROM account_suspensions WHERE user_id = $1;

-- name: SaveSuspension :exec
INSERT INTO account_suspensions (user_id, suspended_by, reason, hidden) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE SET hidden = EXCLUDED.hidden;

-- name: DeleteSuspension :exec
DELETE FROM account_suspensions WHERE user_id = $1;

-- name: ListSuspensions :many
SELECT u.handle, s.reason, s.suspended_at FROM account_suspensions s JOIN users u ON u.id = s.user_id ORDER BY s.suspended_at DESC;

-- name: ListSoleOwnedOrgs :many
-- Las organizaciones que se quedan sin dueña activa sin esta persona: su espacio personal, las que nadie más administra y
-- aquellas cuyas otras dueñas están desactivadas (una suspendida lo está).
SELECT o.* FROM organizations o
WHERE EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = o.id AND m.user_id = sqlc.arg(user_id) AND m.role = 'owner')
  AND NOT EXISTS (SELECT 1 FROM org_members n JOIN users u ON u.id = n.user_id
                  WHERE n.org_id = o.id AND n.role = 'owner' AND n.user_id <> sqlc.arg(user_id) AND u.disabled_at IS NULL);

-- name: ListOwnedOrgIDs :many
SELECT org_id FROM org_members WHERE user_id = $1 AND role = 'owner';

-- name: LockOtherSuspensions :many
SELECT user_id, hidden FROM account_suspensions WHERE user_id <> $1 ORDER BY user_id FOR UPDATE;

-- name: SetSuspensionHidden :exec
UPDATE account_suspensions SET hidden = $2 WHERE user_id = $1;
