-- name: ListProposalFileViews :many
SELECT path, file_hash FROM proposal_file_views
WHERE user_id = sqlc.arg(user_id) AND project_id = sqlc.arg(project_id) AND number = sqlc.arg(number);

-- name: UpsertProposalFileView :exec
INSERT INTO proposal_file_views (user_id, project_id, number, path, file_hash)
VALUES (sqlc.arg(user_id), sqlc.arg(project_id), sqlc.arg(number), sqlc.arg(path), sqlc.arg(file_hash))
ON CONFLICT (user_id, project_id, number, path) DO UPDATE SET file_hash = EXCLUDED.file_hash, seen_at = now();

-- name: DeleteProposalFileView :exec
DELETE FROM proposal_file_views
WHERE user_id = sqlc.arg(user_id) AND project_id = sqlc.arg(project_id) AND number = sqlc.arg(number) AND path = sqlc.arg(path);
