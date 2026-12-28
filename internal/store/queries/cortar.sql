-- Cortar el acceso de una cuenta (internal/accounts/cortar.go). `ids` son la cuenta y los agentes de los que responde.

-- name: CortarCuentas :many
SELECT id FROM users WHERE id = sqlc.arg(user_id)::uuid OR responsible_user_id = sqlc.arg(user_id)::uuid;

-- ---- en toda la instalación ----

-- name: CortarSesiones :execrows
DELETE FROM sessions WHERE user_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: CortarCodigos :exec
DELETE FROM oauth_codes WHERE user_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: CortarTokens :execrows
-- Los suyos, los de sus agentes y los que ella emitió: tiene el secreto.
UPDATE api_tokens SET revoked_at = now(), revoked_by = sqlc.narg(revoker)::uuid
WHERE revoked_at IS NULL AND (user_id = ANY(sqlc.arg(ids)::uuid[]) OR created_by = sqlc.arg(user_id)::uuid);

-- name: CortarAutorizaciones :many
-- En orden de id y con FOR NO KEY UPDATE, como CortarAutorizacionesEnOrg: dos cortes que comparten autorizaciones no se cruzan.
WITH en_orden AS (
    SELECT g.id FROM oauth_grants g
    WHERE g.revoked_at IS NULL AND (g.user_id = ANY(sqlc.arg(ids)::uuid[]) OR g.approved_by = sqlc.arg(user_id)::uuid)
    ORDER BY g.id
    FOR NO KEY UPDATE OF g
)
UPDATE oauth_grants o SET revoked_at = now(), revoked_by = sqlc.narg(revoker)::uuid, revoked_reason = sqlc.arg(reason)::text
FROM en_orden WHERE o.id = en_orden.id
RETURNING o.id;

-- ---- en una organización ----

-- name: CortarEquiposEnOrg :exec
DELETE FROM team_members WHERE org_id = sqlc.arg(org_id) AND user_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: CortarRolesEnOrg :execrows
DELETE FROM project_roles WHERE org_id = sqlc.arg(org_id) AND user_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: CortarAgentesDeOrg :exec
-- La pertenencia de la persona la quita quien la saca; aquí salen sus agentes.
DELETE FROM org_members WHERE org_id = sqlc.arg(org_id) AND user_id = ANY(sqlc.arg(ids)::uuid[]) AND user_id <> sqlc.arg(user_id)::uuid;

-- Salir de una organización quita de cada lista de alcance solo lo de ella y revoca únicamente lo que se quedaría sin lista:
-- una lista vacía significa «todo», así que nada queda vivo con sus listas vaciadas. Lo que no tiene lista no se toca: lo que
-- alcanza lo decide authz en cada petición.

-- Se toman con FOR NO KEY UPDATE: quien está refrescando tiene su token de refresco bloqueado y, al emitir el par nuevo, la
-- clave ajena pide la autorización (FOR KEY SHARE). Con FOR UPDATE los dos se esperaban: abrazo mortal.

-- name: CortarTokensEnOrg :many
-- Los que emitió para agentes de la organización se revocan enteros. Los suyos y de sus agentes pierden los proyectos de ella.
WITH fuera AS (
    SELECT coalesce(array_agg(p.id), '{}'::uuid[]) AS ids FROM projects p WHERE p.org_id = sqlc.arg(org_id)::uuid
), tocados AS (
    SELECT t.id,
        coalesce(t.created_by = sqlc.arg(user_id)::uuid
            AND t.user_id IN (SELECT a.id FROM users a WHERE a.responsible_org_id = sqlc.arg(org_id)::uuid), false) AS de_la_casa,
        ARRAY(SELECT l.id FROM unnest(t.project_ids) AS l(id) WHERE l.id <> ALL (f.ids))::uuid[] AS quedan
    FROM api_tokens t, fuera f
    WHERE t.revoked_at IS NULL AND (
        (t.created_by = sqlc.arg(user_id)::uuid AND t.user_id IN (SELECT a.id FROM users a WHERE a.responsible_org_id = sqlc.arg(org_id)::uuid))
        OR (t.user_id = ANY(sqlc.arg(ids)::uuid[]) AND t.project_ids && f.ids))
    ORDER BY t.id -- siempre en el mismo orden: dos expulsiones a la vez no se esperan la una a la otra
    FOR NO KEY UPDATE OF t
)
UPDATE api_tokens t SET
    project_ids = CASE WHEN x.de_la_casa OR cardinality(x.quedan) = 0 THEN t.project_ids ELSE x.quedan END,
    revoked_at = CASE WHEN x.de_la_casa OR cardinality(x.quedan) = 0 THEN now() END,
    revoked_by = CASE WHEN x.de_la_casa OR cardinality(x.quedan) = 0 THEN sqlc.narg(revoker)::uuid END
FROM tocados x WHERE t.id = x.id
RETURNING t.name, (t.revoked_at IS NOT NULL)::boolean AS revocado;

-- name: CortarCodigosEnOrg :exec
-- Los códigos sin canjear que nombran algo de la organización: la autorización que saldría de ellos reviviría al volver.
DELETE FROM oauth_codes c
WHERE c.user_id = ANY(sqlc.arg(ids)::uuid[]) AND c.used_at IS NULL AND (
    sqlc.arg(org_id)::uuid = ANY(c.org_ids)
    OR c.project_ids && (SELECT coalesce(array_agg(p.id), '{}'::uuid[]) FROM projects p WHERE p.org_id = sqlc.arg(org_id)::uuid));

-- name: CortarAutorizacionesEnOrg :many
-- Las que aprobó para agentes de la organización se revocan enteras. Las suyas y de sus agentes pierden la organización y
-- sus proyectos, y se revocan si no les queda ni una cosa ni la otra.
WITH fuera AS (
    SELECT coalesce(array_agg(p.id), '{}'::uuid[]) AS ids FROM projects p WHERE p.org_id = sqlc.arg(org_id)::uuid
), tocadas AS (
    SELECT g.id,
        coalesce(g.approved_by = sqlc.arg(user_id)::uuid
            AND g.user_id IN (SELECT a.id FROM users a WHERE a.responsible_org_id = sqlc.arg(org_id)::uuid), false) AS de_la_casa,
        ARRAY(SELECT o.id FROM unnest(g.org_ids) AS o(id) WHERE o.id <> sqlc.arg(org_id)::uuid)::uuid[] AS orgs,
        ARRAY(SELECT l.id FROM unnest(g.project_ids) AS l(id) WHERE l.id <> ALL (f.ids))::uuid[] AS proyectos
    FROM oauth_grants g, fuera f
    WHERE g.revoked_at IS NULL AND (
        (g.approved_by = sqlc.arg(user_id)::uuid AND g.user_id IN (SELECT a.id FROM users a WHERE a.responsible_org_id = sqlc.arg(org_id)::uuid))
        OR (g.user_id = ANY(sqlc.arg(ids)::uuid[]) AND (sqlc.arg(org_id)::uuid = ANY(g.org_ids) OR g.project_ids && f.ids)))
    ORDER BY g.id
    FOR NO KEY UPDATE OF g
), corte AS (
    SELECT id, orgs, proyectos, (de_la_casa OR cardinality(orgs) + cardinality(proyectos) = 0) AS entera FROM tocadas
)
UPDATE oauth_grants g SET
    org_ids = CASE WHEN x.entera THEN g.org_ids ELSE nullif(x.orgs, '{}'::uuid[]) END,
    project_ids = CASE WHEN x.entera THEN g.project_ids ELSE nullif(x.proyectos, '{}'::uuid[]) END,
    revoked_at = CASE WHEN x.entera THEN now() END,
    revoked_by = CASE WHEN x.entera THEN sqlc.narg(revoker)::uuid END,
    revoked_reason = CASE WHEN x.entera THEN sqlc.arg(reason)::text ELSE g.revoked_reason END
FROM corte x WHERE g.id = x.id
RETURNING g.id, (g.revoked_at IS NOT NULL)::boolean AS revocada;

-- ---- en ambos casos (org_id nulo: en todas) ----

-- name: CortarRunners :many
-- Revocados, salen además de sus proyectos: uno revocado no vuelve y ningún proyecto tiene que seguir nombrándolo.
WITH revocados AS (
    UPDATE runners SET revoked_at = now(), revoked_by = sqlc.narg(revoker)::uuid, revoked_reason = sqlc.arg(reason)::text
    WHERE revoked_at IS NULL AND owner_user_id = sqlc.arg(user_id)::uuid AND (sqlc.narg(org_id)::uuid IS NULL OR org_id = sqlc.narg(org_id)::uuid)
    RETURNING id
), fuera AS (
    DELETE FROM runner_projects rp USING revocados v WHERE rp.runner_id = v.id
)
SELECT id FROM revocados;

-- name: CortarSesionesDeRunners :many
UPDATE oauth_grants SET revoked_at = now(), revoked_by = sqlc.narg(revoker)::uuid, revoked_reason = sqlc.arg(reason)::text
WHERE revoked_at IS NULL AND runner_id = ANY(sqlc.arg(runners)::uuid[])
RETURNING id;

-- name: CortarTokensDeAutorizaciones :exec
UPDATE oauth_tokens SET revoked_at = now() WHERE grant_id = ANY(sqlc.arg(grants)::uuid[]) AND revoked_at IS NULL;

-- name: CortarInvitaciones :execrows
UPDATE org_invitations SET revoked_at = now()
WHERE (created_by = sqlc.arg(user_id)::uuid OR claimed_by = sqlc.arg(user_id)::uuid) AND used_at IS NULL AND revoked_at IS NULL
  AND (sqlc.narg(org_id)::uuid IS NULL OR org_id = sqlc.narg(org_id)::uuid);

-- Las políticas de CI de las que responde, y las que convierten un trabajo en uno de estos agentes: caducan y alguien con
-- permiso tiene que confirmarlas; reactivar la cuenta no las devuelve.
-- name: CortarPoliticasCI :execrows
UPDATE trust_policies SET expires_at = now(), updated_at = now()
WHERE expires_at > now() AND (created_by = sqlc.arg(user_id)::uuid OR agent_id = ANY(sqlc.arg(ids)::uuid[]))
  AND (sqlc.narg(org_id)::uuid IS NULL OR org_id = sqlc.narg(org_id)::uuid);

-- name: CortarTokensScim :execrows
UPDATE scim_tokens SET revoked_at = now(), revoked_by = sqlc.narg(revoker)::uuid
WHERE created_by = sqlc.arg(user_id)::uuid AND revoked_at IS NULL
  AND (sqlc.narg(org_id)::uuid IS NULL OR org_id = sqlc.narg(org_id)::uuid);

-- ---- las aplicaciones OAuth de una cuenta suspendida y de sus organizaciones ----

-- name: CortarAutorizacionesDeApps :many
-- Lo que cualquiera les dio. En orden de id, como CortarAutorizaciones.
WITH en_orden AS (
    SELECT g.id FROM oauth_grants g JOIN oauth_apps a ON a.id = g.app_id
    WHERE g.revoked_at IS NULL AND (a.owner_user_id = sqlc.arg(user_id)::uuid OR a.owner_org_id = ANY(sqlc.arg(orgs)::uuid[]))
    ORDER BY g.id
    FOR NO KEY UPDATE OF g
)
UPDATE oauth_grants o SET revoked_at = now(), revoked_by = sqlc.narg(revoker)::uuid, revoked_reason = sqlc.arg(reason)::text
FROM en_orden WHERE o.id = en_orden.id
RETURNING o.id;

-- name: CortarCodigosDeApps :exec
DELETE FROM oauth_codes c USING oauth_apps a
WHERE a.id = c.app_id AND (a.owner_user_id = sqlc.arg(user_id)::uuid OR a.owner_org_id = ANY(sqlc.arg(orgs)::uuid[]));

-- name: CortarDispositivosDeApps :exec
DELETE FROM device_codes c USING oauth_apps a
WHERE a.id = c.app_id AND (a.owner_user_id = sqlc.arg(user_id)::uuid OR a.owner_org_id = ANY(sqlc.arg(orgs)::uuid[]));

-- name: CortarTareas :many
-- Pide cancelar las ejecuciones sin terminar que lanzaron esas cuentas; las de otras cuentas, aunque compartan máquina, no.
UPDATE task_runs r SET cancel_at = now(),
    detail = CASE WHEN r.actor_id = sqlc.arg(user_id)::uuid THEN sqlc.arg(detail)::text ELSE sqlc.arg(detail_agents)::text END
FROM projects p
WHERE p.id = r.project_id AND r.actor_id = ANY(sqlc.arg(ids)::uuid[]) AND r.state IN ('queued', 'running') AND r.cancel_at IS NULL
RETURNING r.id, r.task, r.tx, p.org_id, p.slug;
