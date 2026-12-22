-- Accesos con fecha de caducidad (internal/accounts/accesos_caducidad.go, docs/diseno/accesos-con-caducidad.md). Lo que
-- resuelve permisos lee project_roles_live; aquí va lo que pone la fecha y lo que retira lo vencido.

-- name: GetLiveProjectRole :one
SELECT * FROM project_roles_live WHERE id = sqlc.arg(id)::uuid AND project_id = sqlc.arg(project)::uuid;

-- La fila entera, con lo vencido y aquello a lo que se vuelve: para calcular cómo queda al dar, fechar o retirar.
-- name: GetProjectRoleChain :one
SELECT * FROM project_roles WHERE project_id = sqlc.arg(project)::uuid AND user_id = sqlc.arg(member)::uuid;

-- name: SetProjectRoleChain :execrows
UPDATE project_roles SET role = sqlc.arg(role)::text, expires_at = sqlc.narg(expires_at)::timestamptz, expires_set_by = sqlc.narg(set_by)::uuid,
    fallback_role = sqlc.narg(fallback_role)::text, fallback_expires_at = sqlc.narg(fallback_expires_at)::timestamptz,
    fallback2_role = sqlc.narg(fallback2_role)::text, fallback2_expires_at = sqlc.narg(fallback2_expires_at)::timestamptz
WHERE project_id = sqlc.arg(project)::uuid AND user_id = sqlc.arg(member)::uuid AND role <> 'owner';

-- Venció lo de arriba y queda algo a lo que volver: la fila pasa a ser eso. Sin filas si no toca.
-- name: PromoteProjectRole :one
UPDATE project_roles r SET role = v.role, expires_at = v.expires_at,
    fallback_role = NULLIF(v.next_role, ''),
    fallback_expires_at = CASE WHEN v.next_role = '' THEN NULL ELSE r.fallback2_expires_at END,
    fallback2_role = NULL, fallback2_expires_at = NULL
FROM project_roles_live v
WHERE v.id = r.id AND r.project_id = sqlc.arg(project)::uuid AND r.user_id = sqlc.arg(member)::uuid
  AND r.expires_at <= statement_timestamp()
RETURNING r.role;

-- Los que hay que volver a fechar después de un traspaso, que copia las filas sin fecha ni aquello a lo que se vuelve.
-- name: ListDatedProjectRoles :many
SELECT * FROM project_roles WHERE project_id = sqlc.arg(project)::uuid AND user_id IS NOT NULL AND expires_at IS NOT NULL;

-- name: ListExpiredProjectRoles :many
-- En mantenimiento: los de cualquier organización.
SELECT org_id, project_id, user_id FROM project_roles
WHERE expires_at <= statement_timestamp() AND user_id IS NOT NULL
ORDER BY expires_at, id LIMIT sqlc.arg(lim)::int;

-- Solo si sigue vencido y no queda a qué volver: una fecha que se movió mientras tanto salva el acceso.
-- name: DeleteExpiredProjectRole :execrows
DELETE FROM project_roles r
WHERE r.project_id = sqlc.arg(project)::uuid AND r.user_id = sqlc.arg(member)::uuid AND r.expires_at <= statement_timestamp()
  AND NOT EXISTS (SELECT 1 FROM project_roles_live v WHERE v.id = r.id);

-- El vencimiento más próximo, antes de `before`, de un acceso de esas cuentas: ningún token hacia jigd vive más que él.
-- name: NextProjectRoleExpiry :one
SELECT expires_at FROM project_roles_live
WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) AND expires_at IS NOT NULL AND expires_at < sqlc.arg(before)::timestamptz
ORDER BY expires_at LIMIT 1;

-- ---- el corte de un solo proyecto, cuando a la cuenta no le queda por dónde llegar a él ----
-- Como los de cortar.sql para una organización entera: de cada lista sale el proyecto y se revoca lo que se quedaría sin lista,
-- porque una lista vacía significa «todo».

-- name: CortarTokensEnProyecto :many
WITH tocados AS (
    SELECT t.id, array_remove(t.project_ids, sqlc.arg(project)::uuid) AS quedan
    FROM api_tokens t
    WHERE t.revoked_at IS NULL AND t.user_id = ANY(sqlc.arg(ids)::uuid[]) AND sqlc.arg(project)::uuid = ANY(t.project_ids)
    ORDER BY t.id
    FOR NO KEY UPDATE OF t
)
UPDATE api_tokens t SET
    project_ids = CASE WHEN cardinality(x.quedan) = 0 THEN t.project_ids ELSE x.quedan END,
    revoked_at = CASE WHEN cardinality(x.quedan) = 0 THEN now() END
FROM tocados x WHERE t.id = x.id
RETURNING t.name, (t.revoked_at IS NOT NULL)::boolean AS revocado;

-- name: CortarCodigosEnProyecto :exec
DELETE FROM oauth_codes
WHERE user_id = ANY(sqlc.arg(ids)::uuid[]) AND used_at IS NULL AND sqlc.arg(project)::uuid = ANY(project_ids);

-- name: CortarAutorizacionesEnProyecto :many
WITH tocadas AS (
    SELECT g.id, array_remove(g.project_ids, sqlc.arg(project)::uuid) AS quedan,
        cardinality(coalesce(g.org_ids, '{}'::uuid[])) AS orgs
    FROM oauth_grants g
    WHERE g.revoked_at IS NULL AND g.user_id = ANY(sqlc.arg(ids)::uuid[]) AND sqlc.arg(project)::uuid = ANY(g.project_ids)
    ORDER BY g.id
    FOR NO KEY UPDATE OF g
)
UPDATE oauth_grants g SET
    project_ids = CASE WHEN x.orgs + cardinality(x.quedan) = 0 THEN g.project_ids ELSE nullif(x.quedan, '{}'::uuid[]) END,
    revoked_at = CASE WHEN x.orgs + cardinality(x.quedan) = 0 THEN now() END,
    revoked_reason = CASE WHEN x.orgs + cardinality(x.quedan) = 0 THEN sqlc.arg(reason)::text ELSE g.revoked_reason END
FROM tocadas x WHERE g.id = x.id
RETURNING g.id, (g.revoked_at IS NOT NULL)::boolean AS revocada;

-- name: CortarRunnersDeProyecto :execrows
DELETE FROM runner_projects rp USING runners r
WHERE rp.runner_id = r.id AND rp.project_id = sqlc.arg(project)::uuid AND r.owner_user_id = sqlc.arg(member)::uuid;

-- name: CortarPoliticasCIEnProyecto :execrows
UPDATE trust_policies SET expires_at = now(), updated_at = now()
WHERE expires_at > now() AND project_id = sqlc.arg(project)::uuid
  AND (created_by = sqlc.arg(member)::uuid OR agent_id = ANY(sqlc.arg(ids)::uuid[]));
