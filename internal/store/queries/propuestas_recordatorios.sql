-- name: SetProposalReminderDays :exec
INSERT INTO proposal_settings (project_id, review_reminder_days) VALUES (sqlc.arg(project_id), sqlc.arg(review_reminder_days))
ON CONFLICT (project_id) DO UPDATE SET review_reminder_days = EXCLUDED.review_reminder_days, updated_at = now();

-- name: ListDueReviewReminders :many
-- Peticiones de revisión sin contestar, de propuestas abiertas y listas, en las que no pasa nada desde hace los días que pide su
-- proyecto, y de las que no se ha recordado desde entonces. La más quieta primero.
SELECT x.project_id, x.number, x.user_id, x.title, x.since
FROM (
  SELECT r.project_id, r.number, r.user_id, r.reminded_at, p.title, s.review_reminder_days AS days,
    GREATEST(p.updated_at, r.created_at,
      COALESCE((SELECT max(c.created_at) FROM conv_comments c WHERE c.project_id = r.project_id AND c.subject_kind = 'proposal'
                 AND c.subject_key = (SELECT r.number::text) AND c.role = 'comment' AND c.pending_by IS NULL), p.updated_at),
      COALESCE((SELECT max(v.created_at) FROM proposal_verdicts v WHERE v.proposal_id = p.id), p.updated_at))::timestamptz AS since
  FROM proposal_review_requests r
  JOIN proposal_settings s ON s.project_id = r.project_id AND s.review_reminder_days > 0
  JOIN proposals p ON p.project_id = r.project_id AND p.number = r.number AND p.state = 'open' AND NOT p.draft
  JOIN projects j ON j.id = r.project_id AND j.archived_at IS NULL
  JOIN users u ON u.id = r.user_id AND u.disabled_at IS NULL AND u.deleted_at IS NULL
  WHERE NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = r.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT r.number::text)
          AND c.author_id = r.user_id AND c.role = 'comment' AND c.pending_by IS NULL AND c.deleted_at IS NULL AND c.created_at > r.created_at)
    AND NOT EXISTS (SELECT 1 FROM proposal_verdicts v WHERE v.proposal_id = p.id AND v.reviewer_id = r.user_id AND v.created_at > r.created_at)
) x
WHERE x.since < sqlc.arg(now)::timestamptz - x.days * interval '1 day' AND (x.reminded_at IS NULL OR x.reminded_at < x.since)
ORDER BY x.since, x.project_id, x.number, x.user_id
LIMIT sqlc.arg(max_rows);

-- name: SetProposalReviewReminded :exec
UPDATE proposal_review_requests SET reminded_at = sqlc.arg(reminded_at)::timestamptz
WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number) AND user_id = sqlc.arg(user_id);
