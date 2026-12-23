-- Peticiones de unirse a un equipo y mantenedores de equipo (internal/accounts/equipos_peticiones.go).

-- name: CreateTeamJoinRequest :one
INSERT INTO team_join_requests (org_id, team_id, user_id)
VALUES (sqlc.arg(org_id), sqlc.arg(team_id), sqlc.arg(user_id)) RETURNING id;

-- name: CountTeamJoinRequests :one
-- Para los topes de una persona en una organización: las pendientes y las que hizo en el último día, acabaran como acabaran.
-- Las que otra cuenta pidió para ella no le gastan nada.
SELECT (count(*) FILTER (WHERE status = 'pendiente'))::int AS pending,
       (count(*) FILTER (WHERE created_at > now() - interval '24 hours'))::int AS today
FROM team_join_requests WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) AND requested_by IS NULL;

-- name: GetPendingTeamJoinRequest :one
SELECT * FROM team_join_requests WHERE team_id = sqlc.arg(team_id) AND user_id = sqlc.arg(user_id) AND status = 'pendiente';

-- name: GetTeamJoinRequest :one
SELECT * FROM team_join_requests WHERE id = sqlc.arg(id) AND team_id = sqlc.arg(team_id);

-- name: CloseTeamJoinRequest :execrows
UPDATE team_join_requests SET status = sqlc.arg(status), decided_by = sqlc.narg(decided_by), decided_at = now()
WHERE id = sqlc.arg(id) AND status = 'pendiente';

-- name: AcceptPendingTeamJoinRequest :execrows
-- Al entrar al equipo, por la petición o porque alguien la sumó sin más.
UPDATE team_join_requests SET status = 'aceptada', decided_by = sqlc.narg(decided_by), decided_at = now()
WHERE team_id = sqlc.arg(team_id) AND user_id = sqlc.arg(user_id) AND status = 'pendiente';

-- name: ListPendingTeamJoinRequests :many
SELECT r.id, r.user_id, r.created_at, u.handle, u.display_name, coalesce(a.handle, '')::text AS asked_by
FROM team_join_requests r JOIN users u ON u.id = r.user_id LEFT JOIN users a ON a.id = r.requested_by
WHERE r.team_id = sqlc.arg(team_id) AND r.status = 'pendiente'
ORDER BY r.created_at, u.handle;

-- name: IsTeamMember :one
SELECT EXISTS (SELECT 1 FROM team_members WHERE team_id = sqlc.arg(team_id) AND user_id = sqlc.arg(user_id));

-- name: IsTeamMaintainer :one
SELECT EXISTS (SELECT 1 FROM team_members
               WHERE team_id = sqlc.arg(team_id) AND org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) AND maintainer);

-- name: SetTeamMaintainer :execrows
UPDATE team_members SET maintainer = sqlc.arg(maintainer)
WHERE team_id = sqlc.arg(team_id) AND user_id = sqlc.arg(user_id) AND maintainer <> sqlc.arg(maintainer);

-- name: ListTeamMaintainers :many
SELECT user_id FROM team_members WHERE team_id = sqlc.arg(team_id) AND maintainer;

-- name: OldestTeamJoinRequestSince :one
-- La más vieja de las del último día: cuando salga de las 24 horas vuelve a caber una.
SELECT created_at FROM team_join_requests WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) AND requested_by IS NULL AND created_at > now() - interval '24 hours'
ORDER BY created_at LIMIT 1;

-- Pedir que se sume a otra cuenta (equipos_agentes.go): requested_by es quién lo pidió; vacío, la propia persona.

-- name: CreateTeamMemberRequest :one
INSERT INTO team_join_requests (org_id, team_id, user_id, requested_by)
VALUES (sqlc.arg(org_id), sqlc.arg(team_id), sqlc.arg(user_id), sqlc.arg(requested_by)::uuid) RETURNING id;

-- name: CountTeamAsksBy :one
SELECT (count(*) FILTER (WHERE status = 'pendiente'))::int AS pending,
       (count(*) FILTER (WHERE created_at > now() - interval '24 hours'))::int AS today
FROM team_join_requests WHERE org_id = sqlc.arg(org_id) AND requested_by = sqlc.arg(requested_by)::uuid;

-- name: OldestTeamAskBySince :one
SELECT created_at FROM team_join_requests WHERE org_id = sqlc.arg(org_id) AND requested_by = sqlc.arg(requested_by)::uuid AND created_at > now() - interval '24 hours'
ORDER BY created_at LIMIT 1;

-- name: TeamMemberAskedBy :one
-- Está en el equipo porque se aceptó lo que pidió esa cuenta. Si salió y la volvieron a sumar, ya no cuenta.
SELECT EXISTS (SELECT 1 FROM team_join_requests r JOIN team_members m ON m.team_id = r.team_id AND m.user_id = r.user_id
               WHERE r.team_id = sqlc.arg(team_id) AND r.user_id = sqlc.arg(user_id) AND r.requested_by = sqlc.arg(requested_by)::uuid
                 AND r.status = 'aceptada' AND r.decided_at >= m.created_at);
