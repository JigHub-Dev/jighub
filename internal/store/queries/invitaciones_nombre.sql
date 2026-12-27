-- Invitaciones a una persona con cuenta (la nube): entrar en una organización o en un proyecto ajeno se acepta.

-- name: CreateMemberInvite :one
INSERT INTO org_member_invites (org_id, project_id, user_id, role, invited_by, from_directory, by_sso, expires_at, access_expires_at)
VALUES (sqlc.arg(org_id), sqlc.narg(project_id), sqlc.arg(user_id), sqlc.arg(role), sqlc.narg(invited_by), sqlc.arg(from_directory), sqlc.arg(by_sso), sqlc.arg(expires_at), sqlc.narg(access_expires_at))
RETURNING *;

-- La vigente de una organización por su identificador.
-- name: GetMemberInvite :one
SELECT * FROM org_member_invites WHERE id = $1 AND org_id = $2 AND outcome IS NULL AND expires_at > now()
    AND (access_expires_at IS NULL OR access_expires_at > now());

-- name: GetPendingMemberInvite :one
SELECT * FROM org_member_invites
 WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) AND project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid
   AND outcome IS NULL AND expires_at > now();

-- name: CloseMemberInvite :execrows
UPDATE org_member_invites SET outcome = sqlc.arg(outcome)::text, closed_at = now() WHERE id = sqlc.arg(id) AND outcome IS NULL;

-- Las vencidas, y las que darían un acceso que ya caducó, dejan sitio a una nueva.
-- name: RevokeExpiredMemberInvites :exec
UPDATE org_member_invites SET outcome = 'revoked', closed_at = now() WHERE org_id = $1 AND user_id = $2 AND outcome IS NULL AND (expires_at <= now() OR access_expires_at <= now());

-- name: SetDirectoryInviteRole :exec
UPDATE org_member_invites SET role = sqlc.arg(role) WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) AND from_directory AND project_id IS NULL AND outcome IS NULL;

-- Salir de la organización (o la baja por SCIM) anula lo que la persona y sus agentes tenían pendiente en ella: aceptada
-- después, la devolvería o metería a un agente suyo.
-- name: RevokeMemberInvitesOfUser :execrows
UPDATE org_member_invites SET outcome = 'revoked', closed_at = now()
 WHERE org_id = sqlc.arg(org_id) AND (outcome IS NULL OR from_directory AND outcome = 'rejected')
   AND user_id IN (SELECT u.id FROM users u WHERE u.id = sqlc.arg(user_id)::uuid OR u.responsible_user_id = sqlc.arg(user_id)::uuid);

-- name: RevokeMemberInvitesByEmail :execrows
UPDATE org_member_invites i SET outcome = 'revoked', closed_at = now()
 WHERE i.org_id = sqlc.arg(org_id) AND (i.outcome IS NULL OR i.from_directory AND i.outcome = 'rejected')
   AND i.user_id IN (SELECT a.id FROM users u JOIN users a ON a.id = u.id OR a.responsible_user_id = u.id WHERE lower(u.email) = lower(sqlc.arg(email)::text));

-- Las del directorio no vencen ni cuentan para el tope de quien invita a mano.
-- name: CountPendingMemberInvites :one
SELECT count(*)::int FROM org_member_invites WHERE org_id = $1 AND NOT from_directory AND outcome IS NULL AND expires_at > now();

-- El cupo diario de quien invita. El cerrojo, hasta el final de la transacción: dos invitaciones a la vez no se cuentan sin
-- verse, aunque sean en organizaciones distintas.
-- name: LockInviter :exec
SELECT pg_advisory_xact_lock(hashtextextended('invitaciones:' || sqlc.arg(user_id)::uuid::text, 0));

-- name: ListInviteSentTimes :many
SELECT sent_at FROM member_invites_sent WHERE user_id = sqlc.arg(user_id) AND sent_at > sqlc.arg(since) ORDER BY sent_at;

-- name: RecordInviteSent :exec
INSERT INTO member_invites_sent (user_id, sent_at) VALUES (sqlc.arg(user_id), sqlc.arg(sent_at));

-- name: RecentlyRejectedMemberInvite :one
SELECT EXISTS (SELECT 1 FROM org_member_invites
 WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id) AND project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid
   AND outcome = 'rejected' AND closed_at > sqlc.arg(since));

-- name: ListOrgMemberInvites :many
SELECT i.id, i.role, i.created_at, i.expires_at, u.handle, u.kind
  FROM org_member_invites i JOIN users u ON u.id = i.user_id
 WHERE i.org_id = $1 AND i.project_id IS NULL AND i.outcome IS NULL AND i.expires_at > now() AND u.deleted_at IS NULL
 ORDER BY i.created_at DESC;

-- name: ListProjectMemberInvites :many
SELECT i.id, i.role, i.created_at, i.expires_at, i.access_expires_at, u.handle, u.kind
  FROM org_member_invites i JOIN users u ON u.id = i.user_id
 WHERE i.project_id = sqlc.arg(project)::uuid AND i.outcome IS NULL AND i.expires_at > now() AND u.deleted_at IS NULL
   AND (i.access_expires_at IS NULL OR i.access_expires_at > now())
 ORDER BY i.created_at DESC;

-- Las que caducaron hace poco sin contestar. Al entrar o al volver a invitar, la base las cierra y dejan de salir.
-- name: ListExpiredOrgMemberInvites :many
SELECT i.id, i.role, i.created_at, i.expires_at, u.handle, u.kind
  FROM org_member_invites i JOIN users u ON u.id = i.user_id
 WHERE i.org_id = $1 AND i.project_id IS NULL AND i.outcome IS NULL AND i.expires_at <= now() AND i.expires_at > now() - interval '30 days'
   AND u.deleted_at IS NULL
 ORDER BY i.expires_at DESC LIMIT 20;

-- name: ListExpiredProjectMemberInvites :many
SELECT i.id, i.role, i.created_at, i.expires_at, i.access_expires_at, u.handle, u.kind
  FROM org_member_invites i JOIN users u ON u.id = i.user_id
 WHERE i.project_id = sqlc.arg(project)::uuid AND i.outcome IS NULL AND i.expires_at <= now() AND i.expires_at > now() - interval '30 days'
   AND u.deleted_at IS NULL AND (i.access_expires_at IS NULL OR i.access_expires_at > now())
 ORDER BY i.expires_at DESC LIMIT 20;

-- Las que una persona puede contestar: las suyas y las de los agentes de los que responde (con rls.Maintenance).
-- name: ListMyMemberInvites :many
SELECT i.id, i.role, i.expires_at, i.access_expires_at, o.slug AS org_slug, o.name AS org_name,
       coalesce(p.slug, '')::text AS project_slug, coalesce(p.name, '')::text AS project_name,
       u.handle AS invitee, (u.id <> sqlc.arg(user_id)::uuid)::boolean AS for_agent,
       coalesce(b.handle, '')::text AS invited_by, i.created_at
  FROM org_member_invites i
  JOIN users u ON u.id = i.user_id
  JOIN organizations o ON o.id = i.org_id
  LEFT JOIN projects p ON p.id = i.project_id
  LEFT JOIN users b ON b.id = i.invited_by
 WHERE (u.id = sqlc.arg(user_id)::uuid OR (u.kind = 'agent' AND u.responsible_user_id = sqlc.arg(user_id)::uuid))
   AND i.outcome IS NULL AND i.expires_at > now() AND (i.from_directory OR b.disabled_at IS NULL)
   AND (i.access_expires_at IS NULL OR i.access_expires_at > now())
   AND NOT (NOT i.from_directory AND EXISTS (SELECT 1 FROM user_blocks ub WHERE ub.blocker_id = sqlc.arg(user_id)::uuid AND ub.blocked_id = i.invited_by))
 ORDER BY i.created_at DESC
 LIMIT 100;

-- name: HasBlockedInviter :one
-- Quien contesta bloqueó a quien invita: la invitación no le llega, sin que quien la mandó lo note.
SELECT EXISTS (SELECT 1 FROM user_blocks WHERE blocker_id = @blocker AND blocked_id = @inviter);

-- El directorio pide lo que alguien ya había mandado a mano: la invitación pasa a ser suya (con su rol y sin vencimiento).
-- name: AdoptInviteForDirectory :exec
UPDATE org_member_invites SET role = sqlc.arg(role), from_directory = true, by_sso = false, invited_by = sqlc.narg(invited_by), expires_at = sqlc.arg(expires_at)
 WHERE id = sqlc.arg(id) AND outcome IS NULL;

-- La que el directorio tiene pendiente o rechazada (no la que dejó una entrada por SSO): con el alta al primer acceso apagada,
-- solo a quien el directorio pide se le vuelve a ofrecer algo. La baja la anula, también rechazada.
-- name: GetDirectoryInvite :one
SELECT * FROM org_member_invites
 WHERE org_id = $1 AND user_id = $2 AND project_id IS NULL AND from_directory AND NOT by_sso
   AND (outcome IS NULL AND expires_at > now() OR outcome = 'rejected')
 LIMIT 1;

-- Retirada por una persona: a diferencia de las que anula la base, entrar por SSO no la repite.
-- name: WithdrawMemberInvite :execrows
UPDATE org_member_invites SET outcome = 'revoked', closed_at = now(), withdrawn = true WHERE id = $1 AND outcome IS NULL;

-- Si la última invitación a la organización que tuvo la retiraron a mano.
-- name: LastOrgInviteWithdrawn :one
SELECT coalesce((SELECT i.withdrawn FROM org_member_invites i
 WHERE i.org_id = $1 AND i.user_id = $2 AND i.project_id IS NULL ORDER BY i.created_at DESC LIMIT 1), false)::boolean;

-- ¿Tiene invitación sin ser todavía miembro? Las del directorio cuentan en cualquier estado: el proveedor sigue mandando a la
-- persona en sus grupos.
-- name: IsInvitedNotMember :one
SELECT EXISTS (SELECT 1 FROM org_member_invites i
 WHERE i.org_id = sqlc.arg(org_id) AND i.user_id = sqlc.arg(user_id) AND i.project_id IS NULL
   AND (i.from_directory OR i.outcome IS NULL AND i.expires_at > now())
   AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = i.org_id AND m.user_id = i.user_id));

-- Si la organización tiene hoy un proveedor puesto por alguien que administra la instalación: un token SCIM vivo o un inicio
-- de sesión único activo.
-- name: OrgHasAdminDirectory :one
SELECT (EXISTS (
    SELECT 1 FROM scim_tokens t JOIN users u ON u.id = t.created_by
    WHERE t.org_id = sqlc.arg(org_id) AND t.revoked_at IS NULL AND t.expires_at > now() AND u.is_instance_admin AND u.disabled_at IS NULL
) OR EXISTS (
    SELECT 1 FROM sso_connections c JOIN users u ON u.id = c.created_by
    WHERE c.org_id = sqlc.arg(org_id) AND c.state = 'active' AND u.is_instance_admin AND u.disabled_at IS NULL
))::boolean;

-- Si la organización tiene hoy un inicio de sesión único activo puesto por alguien que administra la instalación.
-- name: OrgHasAdminSSO :one
SELECT EXISTS (
    SELECT 1 FROM sso_connections c JOIN users u ON u.id = c.created_by
    WHERE c.org_id = sqlc.arg(org_id) AND c.state = 'active' AND u.is_instance_admin AND u.disabled_at IS NULL
);

-- Los equipos que esperan a que la persona entre (la base los da al entrar).
-- name: AddPendingTeamMember :exec
INSERT INTO scim_team_pending (org_id, team_id, user_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: DeletePendingTeamMember :exec
DELETE FROM scim_team_pending WHERE org_id = sqlc.arg(org_id) AND team_id = sqlc.arg(team_id) AND user_id = sqlc.arg(user_id);

-- name: KeepPendingTeamMembers :exec
DELETE FROM scim_team_pending WHERE org_id = sqlc.arg(org_id) AND team_id = sqlc.arg(team_id) AND NOT (user_id = ANY(sqlc.arg(keep)::uuid[]));

-- name: DeletePendingTeamsOfUser :exec
DELETE FROM scim_team_pending WHERE org_id = sqlc.arg(org_id) AND user_id = sqlc.arg(user_id);
