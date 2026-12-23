-- Acciones de la cola de moderación (internal/accounts/moderacion_acciones.go).

-- name: ModerationHoldsProject :one
SELECT EXISTS (SELECT 1 FROM moderation_actions WHERE project_id = sqlc.arg(project_id)::uuid AND undone_at IS NULL);

-- El editor del diseño propio dice que la instalación lo retiró: mientras siga, los disparadores no dejan publicarlo.

-- name: ModerationHoldsUser :one
SELECT EXISTS (SELECT 1 FROM moderation_actions WHERE user_id = sqlc.arg(user_id)::uuid AND undone_at IS NULL);

-- name: ModerationHoldsOrg :one
SELECT EXISTS (SELECT 1 FROM moderation_actions WHERE organization_id = sqlc.arg(org_id)::uuid AND undone_at IS NULL);

-- Con la página retirada no se publica aviso a los miembros.
-- name: ModerationHoldsOrgPage :one
SELECT EXISTS (SELECT 1 FROM moderation_actions WHERE page_org_id = sqlc.arg(org_id)::uuid AND undone_at IS NULL);
