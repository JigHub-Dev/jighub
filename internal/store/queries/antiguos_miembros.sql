-- Lo que tenía quien salió de una organización porque la quitaron (internal/accounts/reincorporar.go).

-- name: SaveFormerMember :exec
INSERT INTO org_former_members (org_id, user_id, role, teams, projects, removed_by)
VALUES (sqlc.arg(org_id), sqlc.arg(user_id), sqlc.arg(role), sqlc.arg(teams), sqlc.arg(projects), sqlc.narg(removed_by))
ON CONFLICT (org_id, user_id) DO UPDATE SET role = EXCLUDED.role, teams = EXCLUDED.teams, projects = EXCLUDED.projects,
    removed_by = EXCLUDED.removed_by, removed_at = now(), restore_by = NULL;

-- name: GetFormerMember :one
SELECT * FROM org_former_members
WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) AND removed_at > sqlc.arg(since);

-- name: DeleteFormerMember :exec
DELETE FROM org_former_members WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id);

-- name: PurgeFormerMembers :exec
DELETE FROM org_former_members WHERE org_id = sqlc.arg(org_id) AND removed_at <= sqlc.arg(since);

-- name: MarkFormerMemberRestore :exec
UPDATE org_former_members SET restore_by = sqlc.arg(restore_by) WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id);

-- name: ListFormerMembers :many
-- Los que aún no volvieron, de lo más reciente a lo más antiguo.
SELECT f.user_id, f.role, f.teams, f.projects, f.removed_at, f.restore_by, u.handle, u.display_name,
       coalesce(w.handle, '')::text AS removed_by_handle
FROM org_former_members f
JOIN users u ON u.id = f.user_id AND u.deleted_at IS NULL
LEFT JOIN users w ON w.id = f.removed_by
WHERE f.org_id = sqlc.arg(org_id) AND f.removed_at > sqlc.arg(since)
  AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = f.org_id AND m.user_id = f.user_id)
ORDER BY f.removed_at DESC, u.handle
LIMIT 200;
