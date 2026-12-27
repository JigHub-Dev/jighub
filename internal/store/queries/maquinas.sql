-- Máquinas conectadas: códigos de dispositivo (RFC 8628), sesiones de máquina y runners (internal/oauthsrv, internal/runners).

-- name: CreateDeviceCode :exec
INSERT INTO device_codes (device_hash, user_hash, app_id, jkt, public_jwk, machine, machine_os, agent_hint, ip, user_agent, audience,
                          expires_at, interval_s)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13);

-- name: CountPendingDeviceCodesFromIP :one
-- key es la clave de la dirección (tope.OriginKey): la IPv4 o el /64 de una IPv6.
SELECT count(*)::int FROM device_codes
WHERE CASE WHEN pg_input_is_valid(ip, 'inet') AND family(ip::inet) = 6 THEN network(set_masklen(ip::inet, 64))::text ELSE ip END = sqlc.arg(key)::text
  AND state = 'pending' AND expires_at > now();

-- name: GetDeviceCodeForPoll :one
SELECT * FROM device_codes WHERE device_hash = $1 FOR UPDATE;

-- name: GetPendingDeviceCode :one
SELECT d.*, a.client_id AS app_client_id FROM device_codes d JOIN oauth_apps a ON a.id = d.app_id
WHERE d.user_hash = $1 AND d.state = 'pending' AND d.expires_at > now();

-- name: LockPendingDeviceCode :one
SELECT * FROM device_codes WHERE id = $1 AND state = 'pending' AND expires_at > now() FOR UPDATE;

-- El runner de una petición ya aprobada o de un refresco vivo, sin tomar filas: a jigd se le pregunta por él antes de abrir la
-- transacción que emite el token.
-- name: RunnerOfDeviceCode :one
SELECT r.* FROM device_codes d JOIN oauth_grants g ON g.id = d.grant_id JOIN runners r ON r.id = g.runner_id
WHERE d.device_hash = sqlc.arg(device_hash) AND d.jkt = sqlc.arg(jkt) AND d.state = 'approved' AND g.revoked_at IS NULL;

-- name: RunnerOfRefresh :one
SELECT r.* FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id JOIN runners r ON r.id = g.runner_id
WHERE t.token_hash = sqlc.arg(token_hash) AND t.kind = 'refresh' AND t.used_at IS NULL AND t.revoked_at IS NULL AND t.expires_at > now()
  AND g.revoked_at IS NULL AND g.jkt = sqlc.arg(jkt) AND g.app_id = sqlc.arg(app_id);

-- name: PollDeviceCode :exec
UPDATE device_codes SET last_poll_at = $2, interval_s = $3 WHERE id = $1;

-- name: DecideDeviceCode :exec
UPDATE device_codes SET state = $2, decided_by = $3, grant_id = $4 WHERE id = $1;

-- name: RedeemDeviceCode :exec
UPDATE device_codes SET state = 'redeemed' WHERE id = $1;

-- name: PruneDeviceCodes :exec
DELETE FROM device_codes WHERE expires_at < now() - interval '1 day';

-- name: CountDeviceAttempt :one
INSERT INTO device_code_attempts (key, window_start, attempts) VALUES ($1, $2, 1)
ON CONFLICT (key, window_start) DO UPDATE SET attempts = device_code_attempts.attempts + 1
RETURNING attempts;

-- name: RefundDeviceAttempt :exec
UPDATE device_code_attempts SET attempts = attempts - 1 WHERE key = $1 AND window_start = $2 AND attempts > 0;

-- name: PruneDeviceAttempts :exec
DELETE FROM device_code_attempts WHERE window_start < now() - interval '1 day';

-- ---- sesiones de máquina ----

-- name: CreateMachineGrant :one
INSERT INTO oauth_grants (app_id, user_id, scopes, project_ids, jkt, approved_by, machine, machine_os, runner_id, resource)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *;

-- Las sesiones de jig (no de runner) que la persona aprobó, que actúan en su nombre o en el de sus agentes.
-- name: ListMachineGrants :many
SELECT (SELECT max(k.expires_at) FROM oauth_tokens k WHERE k.grant_id = g.id AND k.revoked_at IS NULL)::timestamptz AS tokens_until,
       g.id, g.user_id, g.approved_by, g.scopes, g.project_ids, g.machine, g.machine_os, g.created_at, g.last_used_at, g.last_used_ip,
       u.handle, u.kind AS user_kind, ap.handle AS approver_handle, a.client_id
FROM oauth_grants g
JOIN oauth_apps a ON a.id = g.app_id
JOIN users u ON u.id = g.user_id
JOIN users ap ON ap.id = g.approved_by
WHERE g.jkt <> '' AND g.runner_id IS NULL AND g.revoked_at IS NULL
  AND (g.approved_by = sqlc.arg(person) OR g.user_id = sqlc.arg(person) OR u.responsible_user_id = sqlc.arg(person))
ORDER BY g.created_at DESC, g.id;

-- La sesión viva de esa cuenta con la clave de esta máquina: revocarla corta también lo que jighub le contesta, y su id es
-- la credencial que se autoriza con SSO.
-- name: MachineGrantID :one
SELECT id FROM oauth_grants WHERE jkt = sqlc.arg(jkt) AND user_id = sqlc.arg(user_id) AND runner_id IS NULL AND revoked_at IS NULL
ORDER BY created_at DESC, id LIMIT 1;

-- Una máquina que vuelve a entrar pisa la sesión que tenía: la anterior ya no la puede usar nadie y en la lista solo confunde.
-- name: RevokeReplacedMachineGrants :exec
UPDATE oauth_grants SET revoked_at = now(), revoked_reason = 'la máquina volvió a entrar'
WHERE jkt = sqlc.arg(jkt) AND id <> sqlc.arg(keep) AND runner_id IS NULL AND revoked_at IS NULL;

-- name: RevokeRunnerGrants :exec
WITH g AS (
    UPDATE oauth_grants SET revoked_at = now(), revoked_by = $2, revoked_reason = $3
    WHERE runner_id = $1 AND revoked_at IS NULL RETURNING id
)
UPDATE oauth_tokens SET revoked_at = now() WHERE grant_id IN (SELECT id FROM g) AND revoked_at IS NULL;

-- name: GetProjectNamesByID :many
SELECT p.id, p.slug, p.name, o.slug AS org_slug, p.org_id FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE p.id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY o.slug, p.slug;

-- ---- runners ----

-- name: CreateRunner :one
INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk, machine_os) VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: GetRunner :one
SELECT * FROM runners WHERE id = $1;

-- name: RunnerNameTaken :one
SELECT EXISTS (SELECT 1 FROM runners WHERE org_id = $1 AND lower(name) = lower(sqlc.arg(name)::text) AND revoked_at IS NULL);

-- name: ListRunnersOfOwner :many
-- Las vivas y, un mes, las que se revocaron en el servidor de jig (runners.RevokedInJig): su dueña no lo hizo aquí.
SELECT r.*, o.slug AS org_slug, o.name AS org_name, u.handle AS owner_handle
FROM runners r JOIN organizations o ON o.id = r.org_id JOIN users u ON u.id = r.owner_user_id
WHERE r.owner_user_id = $1
  AND (r.revoked_at IS NULL OR r.revoked_reason = 'revocado en el servidor de jig' AND r.revoked_at > now() - interval '30 days')
ORDER BY r.name, r.id;

-- Los runners de otras personas en organizaciones que la persona dirige: puede revocarlos (por ejemplo si quien lo registró se fue).
-- name: ListRunnersOfMyOrgs :many
SELECT r.*, o.slug AS org_slug, o.name AS org_name, u.handle AS owner_handle
FROM runners r JOIN organizations o ON o.id = r.org_id JOIN users u ON u.id = r.owner_user_id
JOIN org_members m ON m.org_id = r.org_id AND m.user_id = $1 AND m.role = 'owner'
WHERE r.owner_user_id <> $1
  AND (r.revoked_at IS NULL OR r.revoked_reason = 'revocado en el servidor de jig' AND r.revoked_at > now() - interval '30 days')
ORDER BY o.slug, r.name, r.id;

-- name: ListRunnerProjects :many
SELECT p.*, o.slug AS org_slug FROM runner_projects rp
JOIN projects p ON p.id = rp.project_id JOIN organizations o ON o.id = p.org_id
WHERE rp.runner_id = $1 ORDER BY p.slug;

-- name: AddRunnerProject :execrows
INSERT INTO runner_projects (runner_id, project_id, added_by) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: RemoveRunnerProject :execrows
DELETE FROM runner_projects WHERE runner_id = $1 AND project_id = $2;

-- name: ListProjectRunnersRevokedByJig :many
-- Las máquinas del proyecto revocadas en el servidor de jig este mes: se enseñan como «Revocado».
SELECT r.id, r.name, r.machine_os, r.last_seen_at, u.handle AS owner_handle
FROM runner_projects rp
JOIN runners r ON r.id = rp.runner_id
JOIN users u ON u.id = r.owner_user_id
WHERE rp.project_id = $1 AND r.revoked_reason = 'revocado en el servidor de jig' AND r.revoked_at > now() - interval '30 days'
ORDER BY r.name, r.id;

-- name: TouchRunner :exec
UPDATE runners SET last_seen_at = now(), last_seen_ip = $2 WHERE id = $1;

-- name: RevokeRunner :execrows
UPDATE runners SET revoked_at = now(), revoked_by = $2, revoked_reason = $3 WHERE id = $1 AND revoked_at IS NULL;

-- name: ProjectsOfOwn :many
-- Los proyectos donde la cuenta tiene un rol propio (administrar la instalación no cuenta), desde cuándo y cómo llegó a él:
-- 0, creó la organización; 1, lo eligió o responde de él quien puede; 2, la sumaron. A nadie se le pide permiso para sumarlo,
-- así que lo suyo va primero. Es 1: una invitación aceptada (por enlace o por nombre) a la organización o a ese proyecto, el
-- inicio de sesión único o el directorio (SCIM) de la organización, un alta de la administración de la instalación, o haber
-- marcado el proyecto con una estrella. Un enlace SCIM a una cuenta que ya existía solo cuenta con el dominio verificado. De un
-- agente cuenta lo que eligió la persona que responde por él.
WITH quien AS (
    SELECT u.id FROM users u WHERE u.id = sqlc.arg(member)::uuid
    UNION SELECT u.responsible_user_id FROM users u WHERE u.id = sqlc.arg(member)::uuid
)
SELECT p.jigd_project, p.id, min(x.since)::timestamptz AS since,
    (CASE
        WHEN EXISTS (SELECT 1 FROM org_origins o WHERE o.organization_id = p.org_id AND o.created_by IN (SELECT quien.id FROM quien)) THEN 0
        WHEN EXISTS (SELECT 1 FROM org_invitations i WHERE i.org_id = p.org_id AND i.used_by IN (SELECT quien.id FROM quien)
                AND (i.project_id IS NULL OR i.project_id = p.id))
            OR EXISTS (SELECT 1 FROM org_invitation_uses iu JOIN org_invitations i ON i.id = iu.invitation_id
                WHERE i.org_id = p.org_id AND iu.user_id IN (SELECT quien.id FROM quien) AND (i.project_id IS NULL OR i.project_id = p.id))
            OR EXISTS (SELECT 1 FROM org_member_invites v WHERE v.org_id = p.org_id AND v.user_id IN (SELECT quien.id FROM quien)
                AND v.outcome = 'accepted' AND (v.project_id IS NULL OR v.project_id = p.id))
            OR EXISTS (SELECT 1 FROM identities d JOIN sso_connections c ON d.provider = 'sso:' || c.id::text
                WHERE c.org_id = p.org_id AND d.user_id IN (SELECT quien.id FROM quien))
            OR EXISTS (SELECT 1 FROM scim_resources r JOIN users su ON su.id = r.user_id
                LEFT JOIN org_domains od ON od.org_id = r.org_id AND od.verified_at IS NOT NULL AND od.domain = lower(split_part(su.email, '@', 2))
                WHERE r.org_id = p.org_id AND r.kind = 'user' AND r.active AND r.user_id IN (SELECT quien.id FROM quien)
                AND (r.scim_created OR od.id IS NOT NULL))
            OR EXISTS (SELECT 1 FROM org_members om WHERE om.org_id = p.org_id AND om.user_id IN (SELECT quien.id FROM quien)
                AND om.added_by_admin)
            OR EXISTS (SELECT 1 FROM project_roles_live ar JOIN users ad ON ad.id = ar.created_by
                WHERE ar.project_id = p.id AND ar.user_id IN (SELECT quien.id FROM quien) AND ad.is_instance_admin)
            OR EXISTS (SELECT 1 FROM stars st WHERE st.project_id = p.id AND st.user_id IN (SELECT quien.id FROM quien))
            THEN 1
        ELSE 2
    END)::int AS joined
FROM (
    SELECT pj.id AS project_id, GREATEST(m.created_at, pj.created_at) AS since FROM projects pj JOIN org_members m ON m.org_id = pj.org_id
    WHERE m.user_id = sqlc.arg(member)::uuid AND (m.role = 'owner' OR pj.visibility <> 'private')
    UNION ALL
    SELECT pr.project_id, pr.created_at FROM project_roles_live pr WHERE pr.user_id = sqlc.arg(member)::uuid
    UNION ALL
    SELECT pr.project_id, GREATEST(pr.created_at, tm.created_at) FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id
    WHERE tm.user_id = sqlc.arg(member)::uuid
) x JOIN projects p ON p.id = x.project_id
GROUP BY p.id;

-- name: ListProjectRunnerOwners :many
-- De quién son las máquinas asignadas al proyecto, se hayan conectado o no (proposals/maquinas.go).
SELECT DISTINCT u.handle FROM runner_projects rp
JOIN runners r ON r.id = rp.runner_id
JOIN users u ON u.id = r.owner_user_id
WHERE rp.project_id = $1 AND r.revoked_at IS NULL AND u.disabled_at IS NULL
ORDER BY u.handle;

-- name: ListProjectRunners :many
-- Las máquinas asignadas al proyecto que alguna vez dieron señales (cada token que piden las marca, TouchRunner), la más
-- reciente primero. Que sigan pudiendo probarlo lo decide runners.Testers, con el permiso de hoy de su dueña.
SELECT r.* FROM runner_projects rp
JOIN runners r ON r.id = rp.runner_id
JOIN users u ON u.id = r.owner_user_id
WHERE rp.project_id = $1 AND r.revoked_at IS NULL AND u.disabled_at IS NULL AND r.last_seen_at IS NOT NULL
ORDER BY r.last_seen_at DESC, r.id;
