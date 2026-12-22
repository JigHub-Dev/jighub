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
SELECT g.id, g.user_id, g.approved_by, g.scopes, g.project_ids, g.machine, g.machine_os, g.created_at, g.last_used_at, g.last_used_ip,
       u.handle, u.kind AS user_kind, ap.handle AS approver_handle
FROM oauth_grants g
JOIN users u ON u.id = g.user_id
JOIN users ap ON ap.id = g.approved_by
WHERE g.jkt <> '' AND g.runner_id IS NULL AND g.revoked_at IS NULL
  AND (g.approved_by = sqlc.arg(person) OR g.user_id = sqlc.arg(person) OR u.responsible_user_id = sqlc.arg(person))
ORDER BY g.created_at DESC, g.id;

-- Si la clave de esta máquina todavía tiene una sesión viva de esa cuenta: revocarla corta también lo que jighub le contesta.
-- name: MachineGrantAlive :one
SELECT EXISTS (SELECT 1 FROM oauth_grants WHERE jkt = sqlc.arg(jkt) AND user_id = sqlc.arg(user_id) AND runner_id IS NULL AND revoked_at IS NULL)::bool;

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
SELECT r.*, o.slug AS org_slug, o.name AS org_name, u.handle AS owner_handle
FROM runners r JOIN organizations o ON o.id = r.org_id JOIN users u ON u.id = r.owner_user_id
WHERE r.owner_user_id = $1 AND r.revoked_at IS NULL ORDER BY r.name, r.id;

-- Los runners de otras personas en organizaciones que la persona dirige: puede revocarlos (por ejemplo si quien lo registró se fue).
-- name: ListRunnersOfMyOrgs :many
SELECT r.*, o.slug AS org_slug, o.name AS org_name, u.handle AS owner_handle
FROM runners r JOIN organizations o ON o.id = r.org_id JOIN users u ON u.id = r.owner_user_id
JOIN org_members m ON m.org_id = r.org_id AND m.user_id = $1 AND m.role = 'owner'
WHERE r.owner_user_id <> $1 AND r.revoked_at IS NULL ORDER BY o.slug, r.name, r.id;

-- name: ListRunnerProjects :many
SELECT p.*, o.slug AS org_slug FROM runner_projects rp
JOIN projects p ON p.id = rp.project_id JOIN organizations o ON o.id = p.org_id
WHERE rp.runner_id = $1 ORDER BY p.slug;

-- name: AddRunnerProject :execrows
INSERT INTO runner_projects (runner_id, project_id, added_by) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: RemoveRunnerProject :execrows
DELETE FROM runner_projects WHERE runner_id = $1 AND project_id = $2;

-- name: TouchRunner :exec
UPDATE runners SET last_seen_at = now(), last_seen_ip = $2 WHERE id = $1;

-- name: RevokeRunner :execrows
UPDATE runners SET revoked_at = now(), revoked_by = $2, revoked_reason = $3 WHERE id = $1 AND revoked_at IS NULL;

-- name: ProjectsOfOwn :many
-- Los proyectos donde la cuenta tiene un rol propio (administrar la instalación no cuenta), desde cuándo y cómo llegó a la
-- organización: 0, la creó ella; 1, aceptó una invitación; 2, la sumaron. A nadie se le pide permiso para sumarlo, así que lo
-- que eligió va primero. De un agente cuenta lo que eligió la persona que responde por él.
SELECT p.jigd_project, p.id, min(x.since)::timestamptz AS since,
    (CASE
        WHEN EXISTS (SELECT 1 FROM org_origins o WHERE o.organization_id = p.org_id AND o.created_by IN
            (SELECT u.id FROM users u WHERE u.id = sqlc.arg(member)::uuid
             UNION SELECT u.responsible_user_id FROM users u WHERE u.id = sqlc.arg(member)::uuid)) THEN 0
        WHEN EXISTS (SELECT 1 FROM org_invitations i WHERE i.org_id = p.org_id AND i.used_by IN
            (SELECT u.id FROM users u WHERE u.id = sqlc.arg(member)::uuid
             UNION SELECT u.responsible_user_id FROM users u WHERE u.id = sqlc.arg(member)::uuid)) THEN 1
        ELSE 2
    END)::int AS joined
FROM (
    SELECT pj.id AS project_id, GREATEST(m.created_at, pj.created_at) AS since FROM projects pj JOIN org_members m ON m.org_id = pj.org_id
    WHERE m.user_id = sqlc.arg(member)::uuid AND (m.role = 'owner' OR pj.visibility <> 'private')
    UNION ALL
    SELECT pr.project_id, pr.created_at FROM project_roles pr WHERE pr.user_id = sqlc.arg(member)::uuid
    UNION ALL
    SELECT pr.project_id, GREATEST(pr.created_at, tm.created_at) FROM project_roles pr JOIN team_members tm ON tm.team_id = pr.team_id
    WHERE tm.user_id = sqlc.arg(member)::uuid
) x JOIN projects p ON p.id = x.project_id
GROUP BY p.id;

-- name: ListProjectRunners :many
-- Las máquinas asignadas al proyecto que alguna vez dieron señales (cada token que piden las marca, TouchRunner), la más
-- reciente primero. Que sigan pudiendo probarlo lo decide runners.Testers, con el permiso de hoy de su dueña.
SELECT r.* FROM runner_projects rp
JOIN runners r ON r.id = rp.runner_id
JOIN users u ON u.id = r.owner_user_id
WHERE rp.project_id = $1 AND r.revoked_at IS NULL AND u.disabled_at IS NULL AND r.last_seen_at IS NOT NULL
ORDER BY r.last_seen_at DESC, r.id;
