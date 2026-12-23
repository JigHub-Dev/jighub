-- Fecha límite de los issues (internal/issues/fecha_limite.go).

-- name: SetIssueDue :execrows
UPDATE issues SET due_on = sqlc.narg(due_on)::date, due_quiet = NULL, updated_at = now()
WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number);

-- Al transferir un issue, el nuevo se lleva la fecha.
-- name: CopyIssueDue :exec
UPDATE issues SET due_on = (SELECT s.due_on FROM issues s WHERE s.id = sqlc.arg(from_id)),
  due_quiet = (SELECT s.due_quiet FROM issues s WHERE s.id = sqlc.arg(from_id))
WHERE issues.id = sqlc.arg(to_id);

-- Los abiertos que vencen entre since y until y de cuya fecha no se ha avisado: la clave del evento es la de
-- internal/jobs/fecha_limite.go.
-- name: ListIssuesDueUnannounced :many
SELECT i.id, i.project_id, i.number, i.title, i.due_on, i.author_id
FROM issues i
WHERE i.state = 'open' AND i.due_on IS NOT NULL AND i.due_on >= sqlc.arg(since)::date AND i.due_on <= sqlc.arg(until)::date
  AND i.due_quiet IS DISTINCT FROM i.due_on
  AND NOT EXISTS (SELECT 1 FROM events e WHERE e.dedupe_key = 'vence:' || i.id::text || ':' || to_char(i.due_on, 'YYYY-MM-DD'))
  AND i.project_id NOT IN (SELECT x.id FROM projects x WHERE x.issues_off)
ORDER BY i.due_on, i.id
LIMIT sqlc.arg(max_rows);

-- La fecha que trae una importación: no pisa la que ya hubiera ni mueve la fecha de actualización.
-- name: SetImportedIssueDue :execrows
UPDATE issues SET due_on = sqlc.arg(due_on)::date, due_quiet = sqlc.narg(due_quiet)::date
WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number) AND due_on IS NULL;

-- name: ListIssueDueTargets :many
SELECT a.user_id FROM issue_assignees a WHERE a.issue_id = sqlc.arg(issue_id) AND a.user_id IS NOT NULL ORDER BY a.assigned_at;
