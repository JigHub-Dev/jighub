-- Los títulos de muchas referencias de una vez (internal/conv/de_una_vez.go): solo vienen las que existen.

-- name: IssueTitles :many
SELECT number, title FROM issues WHERE project_id = $1 AND number = ANY(@numbers::int[]);

-- name: ProposalTitles :many
SELECT number, title FROM proposals WHERE project_id = $1 AND number = ANY(@numbers::int[]);
