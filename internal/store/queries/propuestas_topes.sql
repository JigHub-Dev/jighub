-- name: LockProposalLimit :exec
-- Hasta el fin de la transacción: dos peticiones a la vez no se saltan un tope de la misma cuenta u organización.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:propuestas:' || current_schema() || ':' || sqlc.arg(subject)::uuid::text, 0));

-- name: PruneProposalAttempts :exec
DELETE FROM proposal_attempts WHERE account = sqlc.arg(account) AND created_at < sqlc.arg(before);

-- name: ListProposalAttemptTimes :many
SELECT created_at FROM proposal_attempts WHERE account = sqlc.arg(account) ORDER BY created_at;

-- name: AddProposalAttempt :exec
INSERT INTO proposal_attempts (account, created_at) VALUES (sqlc.arg(account), sqlc.arg(created_at));

-- name: ListProposalRevisionsBy :many
SELECT rev, created_at
FROM proposal_revisions
WHERE (charged_user = sqlc.arg(account)::uuid OR charged_org = sqlc.arg(account)::uuid) AND outside = sqlc.arg(outside) AND created_at > sqlc.arg(since)
ORDER BY created_at;
