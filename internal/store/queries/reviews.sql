-- name: InsertReview :one
INSERT INTO land_reviews (project_id, tx, state, reviewer_kind, reviewer_id, reviewer_name, body, by_party)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING *;

-- name: GetReview :one
SELECT * FROM land_reviews WHERE id = $1;

-- name: ListReviews :many
SELECT * FROM land_reviews WHERE project_id = $1 AND tx = $2 ORDER BY created_at, id;

-- name: ResolveReview :one
UPDATE land_reviews SET resolved_at = now(), resolved_by = $2, resolution = $3 WHERE id = $1 AND state = 'concern' AND resolved_at IS NULL RETURNING *;

-- name: ReviewSummary :many
SELECT tx,
       count(*) FILTER (WHERE state = 'ok')::bigint AS ok,
       count(*) FILTER (WHERE state = 'concern' AND resolved_at IS NULL)::bigint AS open_concerns,
       count(*) FILTER (WHERE state = 'concern' AND resolved_at IS NOT NULL AND NOT by_party)::bigint AS resolved_concerns
FROM land_reviews WHERE project_id = $1 AND tx = ANY($2::bigint[]) GROUP BY tx;

-- name: ListOpenConcerns :many
SELECT * FROM land_reviews WHERE project_id = $1 AND state = 'concern' AND resolved_at IS NULL ORDER BY created_at DESC LIMIT $2;

-- name: MarkReviewSynced :exec
UPDATE land_reviews SET jig_note_id = $2, jig_synced_at = now() WHERE id = $1;

-- name: ForgetReviewNotes :exec
-- Al volver a enlazar con jig, los ids de nota pueden ser ya de otra nota: cerrar un reparo de antes no toca jig.
UPDATE land_reviews SET jig_note_id = NULL, jig_synced_at = NULL WHERE project_id = $1 AND jig_note_id IS NOT NULL;

-- ---- solicitudes de revisión ----

-- name: InsertReviewRequest :one
INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_user_id, requested_by_kind, requested_by_id, requested_by_name, note)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (project_id, tx, lower(requested_name)) WHERE state = 'pending' DO NOTHING
RETURNING *;

-- name: PendingReviewRequest :one
SELECT * FROM review_requests WHERE project_id = $1 AND tx = $2 AND lower(requested_name) = lower($3) AND state = 'pending';

-- name: GetReviewRequest :one
SELECT * FROM review_requests WHERE id = $1;

-- name: ListReviewRequests :many
SELECT * FROM review_requests WHERE project_id = $1 AND tx = $2 ORDER BY created_at, id;

-- name: WithdrawReviewRequest :one
UPDATE review_requests SET state = 'withdrawn', closed_at = now(), closed_by = $2 WHERE id = $1 AND state = 'pending' RETURNING *;

-- name: CompleteReviewRequests :many
UPDATE review_requests SET state = 'done', closed_at = now(), closed_by = $4, review_id = $5
WHERE project_id = $1 AND tx = $2 AND lower(requested_name) = lower($3) AND state = 'pending' RETURNING *;

-- name: InsertReviewRequestNotice :exec
INSERT INTO conv_notices (recipient_user_id, recipient_agent, project_id, kind, subject_kind, subject_key, from_name, excerpt, request_id, mail_pending, stranger)
VALUES (sqlc.narg(recipient_user_id)::uuid, sqlc.narg(recipient_agent)::text, sqlc.arg(project_id)::uuid, 'review_request', 'land',
    sqlc.arg(subject_key)::text, sqlc.arg(from_name)::text, sqlc.arg(excerpt)::text, sqlc.narg(request_id)::uuid,
    NOT sqlc.arg(quiet)::boolean, sqlc.arg(stranger)::boolean);

-- name: MarkReviewRequestNoticesRead :exec
UPDATE conv_notices SET read_at = now() WHERE request_id = $1 AND read_at IS NULL;

-- name: ReviewCandidates :many
SELECT u.id, u.handle, u.display_name, u.kind, u.responsible_user_id, COALESCE(r.handle, '')::text AS responsible_handle
FROM users u LEFT JOIN users r ON r.id = u.responsible_user_id
WHERE u.disabled_at IS NULL AND (
    EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = $1 AND m.user_id = u.id)
    OR (u.kind = 'agent' AND (u.responsible_org_id = $1 OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = $1 AND m.user_id = u.responsible_user_id))))
ORDER BY u.kind, u.handle;

-- name: UpsertFileView :exec
INSERT INTO file_views (user_id, project_id, tx, path, diff_hash) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id, project_id, tx, path) DO UPDATE SET diff_hash = EXCLUDED.diff_hash, seen_at = now();

-- name: DeleteFileView :exec
DELETE FROM file_views WHERE user_id = $1 AND project_id = $2 AND tx = $3 AND path = $4;

-- name: ListFileViews :many
SELECT path, diff_hash FROM file_views WHERE user_id = $1 AND project_id = $2 AND tx = $3 ORDER BY path;

-- name: CountFileViews :one
SELECT count(*)::bigint FROM file_views WHERE user_id = $1 AND project_id = $2 AND tx = $3;

-- name: ReviewsSize :one
-- Lo que pesan las revisiones de un cambio, sin leerlas: con eso se aparta la memoria antes.
SELECT COALESCE(sum(octet_length(body) + octet_length(resolution)), 0)::bigint AS bytes, count(*)::bigint AS entries
FROM land_reviews WHERE project_id = $1 AND tx = $2;
