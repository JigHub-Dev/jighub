-- name: ListProjectsByJigdName :many
-- El emisor de tokens hacia jigd: el nombre es único en jigd, pero jighub solo lo exige único por organización, así que quien pide
-- un token tiene que poder en todos los que lo usen.
SELECT * FROM projects WHERE jigd_project = $1;

-- name: ListProjectsByJigdNames :many
SELECT * FROM projects WHERE jigd_project = ANY(sqlc.arg(names)::text[]);

-- name: ProposalTrunkRetired :one
-- El emisor solo deja a jighub cerrar por su cuenta un tronco que abrió para una propuesta y ya dio por cerrado: tiene que haber
-- alguna fila con ese nombre en ese proyecto de jigd y ninguna viva.
SELECT COALESCE(bool_and(t.closed_at IS NOT NULL), false)::boolean AS retired
FROM proposal_trunks t
JOIN proposals p ON p.id = t.proposal_id
JOIN projects pr ON pr.id = p.project_id
WHERE pr.jigd_project = $1 AND t.name = $2 AND pr.jigd_doubt_ms IS NULL;
