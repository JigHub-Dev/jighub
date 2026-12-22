-- A qué organización pertenece el dato de un trabajo de la cola (internal/jobs/alcance.go). Se leen con contexto de
-- mantenimiento, una columna y por id; el trabajo corre después estrechado a esa organización.

-- name: OrgOfProject :one
SELECT org_id FROM projects WHERE id = $1;

-- name: OrgOfWebhookDelivery :one
SELECT w.org_id FROM webhook_deliveries d JOIN webhooks w ON w.id = d.webhook_id WHERE d.id = $1;

-- name: OrgOfImport :one
SELECT org_id FROM project_imports WHERE id = $1;

-- name: OrgOfMirror :one
SELECT org_id FROM project_mirrors WHERE id = $1;

-- name: OrgOfPushMirror :one
SELECT org_id FROM project_push_mirrors WHERE id = $1;

-- name: OrgOfMigration :one
SELECT org_id FROM migrations WHERE id = $1;

-- name: OrgOfAccountImport :one
SELECT org_id FROM account_imports WHERE id = $1;
