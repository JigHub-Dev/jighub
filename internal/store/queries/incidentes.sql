-- Notas de postmortem y dueños de los incidentes del verificador (docs/BACKLOG.md, «Incidentes»).

-- name: InsertIncidentNote :one
INSERT INTO incident_notes (project_id, incident_id, author_id, body) VALUES ($1, $2, $3, $4) RETURNING id, created_at;

-- name: ListIncidentNotes :many
SELECT n.id, n.body, n.created_at, n.author_id, u.handle AS author_handle, u.display_name AS author_name
FROM incident_notes n LEFT JOIN users u ON u.id = n.author_id
WHERE n.project_id = sqlc.arg(project_id) AND n.incident_id = sqlc.arg(incident_id)
ORDER BY n.created_at, n.id
LIMIT sqlc.arg(max_rows)::int OFFSET sqlc.arg(skip)::int;

-- name: CountNotesOfIncident :one
SELECT count(*)::int FROM incident_notes WHERE project_id = $1 AND incident_id = $2;

-- name: CountIncidentNotes :many
SELECT incident_id, count(*)::int AS notes FROM incident_notes WHERE project_id = $1 GROUP BY incident_id;

-- name: ListIncidentOwners :many
SELECT o.incident_id, o.claimed_at, u.handle, u.display_name
FROM incident_owners o JOIN users u ON u.id = o.user_id
WHERE o.project_id = $1;

-- name: DeleteIncidentNote :one
-- Solo la propia: eliminar para siempre texto ajeno no lo decide una sola persona. Devuelve lo que ocupaba.
DELETE FROM incident_notes WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND incident_id = sqlc.arg(incident_id)
    AND author_id = sqlc.arg(author_id)::uuid
RETURNING octet_length(body)::int;
