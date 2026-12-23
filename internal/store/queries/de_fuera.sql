-- La cola de lo que llega de fuera (community/outside.go): lo abierto del proyecto, lo más reciente primero. Quién es de fuera se
-- decide en Go con los permisos.

-- name: ListOpenIssuesForOutside :many
SELECT i.number, i.title, i.created_at, u.id AS author_id FROM issues i JOIN users u ON u.id = i.author_id
WHERE i.project_id = sqlc.arg(project_id) AND i.state = 'open' ORDER BY i.number DESC LIMIT sqlc.arg(most)::int;

-- name: ListOpenDiscussionsForOutside :many
SELECT d.number, d.title, d.created_at, u.id AS author_id FROM discussions d JOIN users u ON u.id = d.author_id
WHERE d.project_id = sqlc.arg(project_id) AND d.state = 'abierta' AND NOT d.hidden ORDER BY d.number DESC LIMIT sqlc.arg(most)::int;

-- name: ListOpenProposalsForOutside :many
SELECT p.number, p.title, p.created_at, u.id AS author_id FROM proposals p JOIN users u ON u.id = p.author_id
WHERE p.project_id = sqlc.arg(project_id) AND p.state = 'open' ORDER BY p.number DESC LIMIT sqlc.arg(most)::int;
