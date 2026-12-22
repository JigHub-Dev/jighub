-- Peticiones de unirse a un equipo y mantenedores de equipo (internal/accounts/equipos_peticiones.go).

-- name: CreateTeamJoinRequest :one
INSERT INTO team_join_requests (org_id, team_id, user_id)
VALUES (sqlc.arg(org_id), sqlc.arg(team_id), sqlc.arg(user_id)) RETURNING id;

-- name: CountTeamJoinRequests :one
-- Para los topes de una persona en una organización: las pendientes y las que hizo en el último día, acabaran como acabaran.
SELECT (count(*) FILTER (WHERE status = 'pendiente'))::int AS pending,
       (count(*) FILTER (WHERE created_at > now() - interval '24 hours'))::int AS today
FROM team_join_requests WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id);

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
SELECT r.id, r.user_id, r.created_at, u.handle, u.display_name
FROM team_join_requests r JOIN users u ON u.id = r.user_id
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
