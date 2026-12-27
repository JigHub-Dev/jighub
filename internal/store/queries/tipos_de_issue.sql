-- Tipos de issue de una organización (internal/issues/tipos.go, docs/diseno/TIPOS-DE-ISSUE.md). Un tipo solo vale en los
-- proyectos de su organización: cada consulta que lo pone o lo lee lo comprueba.

-- name: ListIssueTypes :many
SELECT t.id, t.org_id, t.name, t.color, (SELECT count(*) FROM issues i WHERE i.type_id = t.id)::integer AS uses
FROM issue_types t WHERE t.org_id = $1 ORDER BY lower(t.name);

-- name: IssueTypesForOrgs :many
SELECT * FROM issue_types WHERE org_id = ANY(sqlc.arg(org_ids)::uuid[]);

-- name: IssueTypesSeeded :one
SELECT EXISTS(SELECT 1 FROM issue_types_seeded WHERE org_id = sqlc.arg(org_id));

-- Los tipos de fábrica, la primera vez: la marca y los tipos entran juntos.
-- name: SeedIssueTypes :exec
WITH nueva AS (
    INSERT INTO issue_types_seeded (org_id) VALUES (sqlc.arg(org_id)) ON CONFLICT DO NOTHING RETURNING org_id
)
INSERT INTO issue_types (org_id, name, color)
SELECT nueva.org_id, d.name, d.color FROM nueva CROSS JOIN (
    SELECT 'Error'::text AS name, 'a34b45'::text AS color
    UNION ALL SELECT 'Función', '4a6691'
    UNION ALL SELECT 'Tarea', '6b7280') d
ON CONFLICT DO NOTHING;

-- name: LockIssueTypes :one
SELECT org_id FROM issue_types_seeded WHERE org_id = $1 FOR UPDATE;

-- name: CountIssueTypes :one
SELECT count(*)::integer FROM issue_types WHERE org_id = $1;

-- name: InsertIssueType :one
INSERT INTO issue_types (org_id, name, color) VALUES ($1, $2, $3) RETURNING *;

-- name: UpdateIssueType :execrows
UPDATE issue_types SET name = $3, color = $4 WHERE id = $1 AND org_id = $2;

-- name: DeleteIssueType :execrows
DELETE FROM issue_types WHERE id = $1 AND org_id = $2;

-- Sin filas si el tipo no es de la organización del proyecto del issue.
-- name: SetIssueType :execrows
UPDATE issues SET type_id = sqlc.narg(type_id)::uuid, updated_at = now()
WHERE issues.project_id = sqlc.arg(project_id) AND issues.number = sqlc.arg(number)
  AND (sqlc.narg(type_id)::uuid IS NULL OR EXISTS (
        SELECT 1 FROM issue_types t JOIN projects p ON p.org_id = t.org_id
        WHERE t.id = sqlc.narg(type_id)::uuid AND p.id = sqlc.arg(project_id)));

-- El tipo que traía un issue de un origen externo (internal/issues/importar.go): solo si no tiene ya uno, y sin tocar las
-- fechas del origen. Sin filas si ya lo tiene o el tipo no es de la organización del proyecto.
-- name: SetImportedIssueType :execrows
UPDATE issues SET type_id = sqlc.arg(type_id)::uuid
WHERE issues.project_id = sqlc.arg(project_id) AND issues.number = sqlc.arg(number) AND issues.type_id IS NULL
  AND EXISTS (SELECT 1 FROM issue_types t JOIN projects p ON p.org_id = t.org_id
        WHERE t.id = sqlc.arg(type_id)::uuid AND p.id = sqlc.arg(project_id));

-- Traspaso de un proyecto a otra organización: cada issue se queda con el tipo de la nueva que se llame igual, o sin tipo.
-- Cruza organizaciones: va en mantenimiento.
-- name: MoveIssueTypesToOrg :exec
UPDATE issues SET type_id = (
    SELECT n.id FROM issue_types o JOIN issue_types n ON lower(n.name) = lower(o.name)
    WHERE o.id = issues.type_id AND n.org_id = sqlc.arg(org_id))
WHERE issues.project_id = sqlc.arg(project_id) AND issues.type_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM issue_types t WHERE t.id = issues.type_id AND t.org_id = sqlc.arg(org_id));
