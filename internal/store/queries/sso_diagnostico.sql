-- name: ListSSOFailures :many
SELECT a.at, a.ip, a.detail
FROM audit_events a
WHERE a.org_id = $1 AND a.action = 'sso.login.failed' AND a.at > now() - interval '30 days'
ORDER BY a.at DESC, a.id DESC LIMIT $2;
