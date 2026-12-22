-- Títulos que la web enseña al lado de un motivo que solo nombra «propuesta #n» (web/motivo_titulo.go). `token` es una de las
-- marcas pedidas si en ese proyecto es la de esa propuesta, y vacío si ninguna lo es. Puede traer de más (cruza proyectos,
-- números y marcas): quien llama se queda con lo que pidió y ya comprobó que se leen esos proyectos.
-- name: ListProposalTitles :many
SELECT p.project_id, p.number, p.title, COALESCE(m.token, '')::text AS token
FROM proposals p
LEFT JOIN change_marks m ON m.project_id = p.project_id AND m.proposal = p.number AND m.token = ANY(sqlc.arg(tokens)::text[])
WHERE p.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND p.number = ANY(sqlc.arg(numbers)::int[]);
