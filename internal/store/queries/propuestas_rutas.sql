-- name: SetProposalLabelRules :exec
INSERT INTO proposal_settings (project_id, label_rules) VALUES (sqlc.arg(project_id), sqlc.arg(label_rules))
ON CONFLICT (project_id) DO UPDATE SET label_rules = EXCLUDED.label_rules, updated_at = now();

-- name: InsertProposalAutoLabel :execrows
INSERT INTO proposal_auto_labels (project_id, number, label_id) VALUES (sqlc.arg(project_id), sqlc.arg(number), sqlc.arg(label_id))
ON CONFLICT (project_id, number, label_id) DO NOTHING;

-- name: DeleteProposalAutoLabel :exec
DELETE FROM proposal_auto_labels WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number) AND label_id = sqlc.arg(label_id);
