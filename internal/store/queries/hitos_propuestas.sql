-- Hito de una propuesta (internal/issues/hito_propuesta.go).

-- name: SetProposalMilestone :execrows
UPDATE proposals SET milestone_id = sqlc.narg(milestone_id)
WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number) AND milestone_id IS DISTINCT FROM sqlc.narg(milestone_id);

-- name: GetProposalMilestone :one
SELECT m.id, m.title, m.state FROM proposals p JOIN milestones m ON m.id = p.milestone_id AND m.project_id = p.project_id
WHERE p.project_id = sqlc.arg(project_id) AND p.number = sqlc.arg(number);

-- name: ListMilestoneProposals :many
SELECT number, title, state, draft, author_name FROM proposals
WHERE project_id = sqlc.arg(project_id) AND milestone_id = sqlc.arg(milestone_id)::uuid
ORDER BY (state = 'open') DESC, number DESC LIMIT sqlc.arg(max_rows);

-- name: CountMilestoneProposals :many
SELECT state, count(*)::bigint AS n FROM proposals
WHERE project_id = sqlc.arg(project_id) AND milestone_id = sqlc.arg(milestone_id)::uuid GROUP BY state;

-- name: OpenMilestoneProposals :many
SELECT number FROM proposals
WHERE project_id = sqlc.arg(project_id) AND milestone_id = sqlc.arg(milestone_id)::uuid AND state = 'open'
ORDER BY number LIMIT sqlc.arg(max_rows);
