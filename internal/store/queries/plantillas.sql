-- Plantillas de proyecto (docs/diseno/plantillas-de-proyecto.md).

-- name: MarkProjectTemplate :exec
INSERT INTO project_templates (project_id, marked_by) VALUES ($1, $2) ON CONFLICT (project_id) DO NOTHING;

-- name: UnmarkProjectTemplate :execrows
DELETE FROM project_templates WHERE project_id = $1;

-- name: IsProjectTemplate :one
SELECT EXISTS (SELECT 1 FROM project_templates WHERE project_id = $1)::boolean AS is_template;

-- name: LockProjectTemplate :one
-- Al registrar el proyecto nuevo: que la plantilla siga marcada y no cambie de visibilidad hasta confirmar.
SELECT p.visibility FROM projects p JOIN project_templates t ON t.project_id = p.id WHERE p.id = $1 FOR SHARE OF p, t;

-- name: ListProjectTemplates :many
-- Las de esas organizaciones y las públicas. Quien la llama filtra además por lo que la persona puede leer (con rls.Maintenance).
SELECT sqlc.embed(p), o.slug AS org_slug FROM project_templates t
JOIN projects p ON p.id = t.project_id
JOIN organizations o ON o.id = p.org_id
WHERE p.org_id = ANY(sqlc.arg(orgs)::uuid[]) OR p.visibility = 'public'
ORDER BY (p.org_id = ANY(sqlc.arg(orgs)::uuid[])) DESC, o.slug, p.slug
LIMIT 500;

-- name: SetImportWriteDigest :exec
UPDATE project_import_writes SET tree_digest = sqlc.arg(tree_digest) WHERE import_id = sqlc.arg(import_id);
