-- Veredictos de las propuestas (internal/proposals/veredictos.go).

-- name: InsertProposalVerdict :one
INSERT INTO proposal_verdicts (project_id, proposal_id, reviewer_id, rev, verdict, comment_id, token_id, limited, by_suggestion)
VALUES (sqlc.arg(project_id), sqlc.arg(proposal_id), sqlc.arg(reviewer_id), sqlc.arg(rev), sqlc.arg(verdict), sqlc.narg(comment_id), sqlc.narg(token_id), sqlc.arg(limited), sqlc.arg(by_suggestion))
RETURNING *;

-- De cada persona, en cada propuesta pedida, su último veredicto que no es «solo comentario», retirado o no: retirar el último no
-- revive el anterior. Vale para una propuesta y para una página de la lista.
-- name: ListLatestProposalVerdicts :many
SELECT DISTINCT ON (v.proposal_id, v.reviewer_id) v.id, v.proposal_id, v.reviewer_id, u.handle, u.kind, v.rev, v.verdict, v.comment_id,
       v.token_id, v.limited, v.created_at, v.closed_at, v.related, v.by_suggestion
FROM proposal_verdicts v JOIN users u ON u.id = v.reviewer_id
WHERE v.project_id = sqlc.arg(project_id) AND v.proposal_id = ANY(sqlc.arg(proposal_ids)::uuid[]) AND v.verdict <> 'comment'
ORDER BY v.proposal_id, v.reviewer_id, v.created_at DESC, v.id DESC;

-- name: MarkProposalVerdictRelated :exec
UPDATE proposal_verdicts SET related = true WHERE id = sqlc.arg(id);

-- name: GetProposalVerdict :one
SELECT v.id, v.reviewer_id, u.handle, v.rev, v.verdict, v.closed_at
FROM proposal_verdicts v JOIN users u ON u.id = v.reviewer_id
WHERE v.proposal_id = sqlc.arg(proposal_id) AND v.id = sqlc.arg(id);

-- name: CloseProposalVerdict :execrows
UPDATE proposal_verdicts SET closed_at = now(), closed_by = sqlc.arg(closed_by)::uuid, closed_reason = sqlc.arg(closed_reason)
WHERE proposal_id = sqlc.arg(proposal_id) AND id = sqlc.arg(id) AND closed_at IS NULL;

-- name: UpsertProposalReviewSettings :exec
INSERT INTO proposal_settings (project_id, review_required, review_dismiss_on_push, review_min, review_ask_owners)
VALUES (sqlc.arg(project_id), sqlc.arg(review_required), sqlc.arg(review_dismiss_on_push), sqlc.arg(review_min), sqlc.arg(review_ask_owners))
ON CONFLICT (project_id) DO UPDATE SET review_required = excluded.review_required, review_dismiss_on_push = excluded.review_dismiss_on_push,
    review_min = excluded.review_min, review_ask_owners = excluded.review_ask_owners, updated_at = now();
