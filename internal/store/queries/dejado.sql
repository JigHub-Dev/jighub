-- Lo que unas cuentas (y los agentes de los que responden) dejan puesto y sigue ahí cuando se van (internal/web/dejado.go).
-- Quién puede ver cada cosa lo decide quien llama, antes de enseñarla o de contarla.

-- name: DejadoWebhooks :many
SELECT w.id, w.org_id, o.slug AS org_slug, w.project_id, p.slug AS project_slug, w.name, w.url_host, w.active, w.paused_at,
       w.agent_authors, w.created_by, u.responsible_user_id
FROM webhooks w
JOIN organizations o ON o.id = w.org_id
JOIN users u ON u.id = w.created_by
LEFT JOIN projects p ON p.id = w.project_id
WHERE (w.created_by = ANY(sqlc.arg(accounts)::uuid[]) OR u.responsible_user_id = ANY(sqlc.arg(accounts)::uuid[]))
  AND (sqlc.narg(org_id)::uuid IS NULL OR w.org_id = sqlc.narg(org_id)::uuid)
  AND (sqlc.narg(project_id)::uuid IS NULL OR w.project_id = sqlc.narg(project_id)::uuid)
ORDER BY o.slug, p.slug NULLS FIRST, w.created_at, w.id;

-- name: DejadoSecretos :many
SELECT s.project_id, o.slug AS org_slug, p.slug AS project_slug, s.name, s.updated_by, u.responsible_user_id
FROM task_secrets s
JOIN projects p ON p.id = s.project_id
JOIN organizations o ON o.id = p.org_id
JOIN users u ON u.id = s.updated_by
WHERE (s.updated_by = ANY(sqlc.arg(accounts)::uuid[]) OR u.responsible_user_id = ANY(sqlc.arg(accounts)::uuid[]))
  AND (sqlc.narg(org_id)::uuid IS NULL OR p.org_id = sqlc.narg(org_id)::uuid)
  AND (sqlc.narg(project_id)::uuid IS NULL OR s.project_id = sqlc.narg(project_id)::uuid)
ORDER BY o.slug, p.slug, s.name;

-- name: DejadoTokens :many
-- Tokens de agentes de la organización que emitieron esas cuentas y alcanzan ese proyecto: quitarlas de él no los toca.
SELECT t.name, t.created_by, a.id AS agent_id, a.handle AS agent_handle
FROM api_tokens t
JOIN users a ON a.id = t.user_id AND a.kind = 'agent' AND a.responsible_org_id = sqlc.arg(org_id)::uuid AND a.deleted_at IS NULL
WHERE t.created_by = ANY(sqlc.arg(accounts)::uuid[]) AND sqlc.arg(project_id)::uuid = ANY(t.project_ids)
  AND t.revoked_at IS NULL AND t.expires_at > now()
ORDER BY a.handle, t.name;
