-- ---- usuarios, agentes y perfiles ----

-- name: CreateAgent :one
INSERT INTO users (handle, display_name, kind, responsible_user_id, responsible_org_id, bio, created_by)
VALUES ($1, $2, 'agent', $3, $4, $5, $6) RETURNING *;

-- name: UpdateProfile :one
UPDATE users SET display_name = $2, bio = $3, updated_at = now() WHERE id = $1 RETURNING *;

-- name: SetUserDisabled :exec
UPDATE users SET disabled_at = $2, updated_at = now() WHERE id = $1;

-- name: SetUserEmail :exec
UPDATE users SET email = $2, updated_at = now() WHERE id = $1;

-- name: ListAgentsOfUser :many
SELECT * FROM users WHERE kind = 'agent' AND responsible_user_id = $1 ORDER BY handle;

-- name: ListAgentsOfOrg :many
SELECT * FROM users WHERE kind = 'agent' AND responsible_org_id = $1 ORDER BY handle;

-- name: ListAgentsOfOrgs :many
SELECT * FROM users WHERE kind = 'agent' AND responsible_org_id = ANY(sqlc.arg(orgs)::uuid[]) ORDER BY handle;

-- ---- organizaciones y miembros ----

-- name: GetOrg :one
SELECT * FROM organizations WHERE id = $1;

-- name: ListOrgsByIDs :many
SELECT * FROM organizations WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ListProjectIDsOfOrgs :many
SELECT id FROM projects WHERE org_id = ANY(sqlc.arg(org_ids)::uuid[]);

-- name: CreateOrg :one
INSERT INTO organizations (slug, name, private) VALUES ($1, $2, $3) RETURNING *;

-- name: ListOrgsForUser :many
SELECT o.id, o.slug, o.name, o.created_at, m.role
FROM organizations o JOIN org_members m ON m.org_id = o.id WHERE m.user_id = $1 ORDER BY o.name;

-- name: ListMemberOrgs :many
-- Las organizaciones de una cuenta, enteras (con rls.Maintenance: es lo suyo en varias).
SELECT o.* FROM organizations o JOIN org_members m ON m.org_id = o.id WHERE m.user_id = $1 ORDER BY o.name;

-- name: GetOrgMemberRole :one
SELECT role FROM org_members WHERE org_id = $1 AND user_id = $2;

-- name: ListOrgMembers :many
SELECT m.org_id, m.user_id, m.role, m.created_at, u.handle, u.display_name, u.kind, u.disabled_at,
       (m.owner_offered_at IS NOT NULL)::boolean AS owner_pending,
       -- La puso el directorio y sigue activa en él (a una dueña SCIM no la puede quitar: no cuenta).
       (m.role <> 'owner'
         AND EXISTS (SELECT 1 FROM scim_resources r WHERE r.org_id = m.org_id AND r.user_id = m.user_id AND r.kind = 'user' AND r.active)
         AND EXISTS (SELECT 1 FROM scim_tokens t WHERE t.org_id = m.org_id AND t.revoked_at IS NULL AND t.expires_at > now()))::boolean AS from_directory
FROM org_members m JOIN users u ON u.id = m.user_id WHERE m.org_id = $1 ORDER BY u.kind, u.handle;

-- name: OrgMemberActiveInDirectory :one
SELECT EXISTS (SELECT 1 FROM scim_resources WHERE org_id = $1 AND user_id = sqlc.arg(user_id)::uuid AND kind = 'user' AND active);

-- name: UpsertOrgMember :exec
INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, $3)
ON CONFLICT (org_id, user_id) DO UPDATE SET role = EXCLUDED.role;

-- name: MarkOrgMemberByAdmin :exec
-- Sumada por la administración de la instalación: para el recorte del token (ProjectsOfOwn) no es «la sumaron».
UPDATE org_members SET added_by_admin = true WHERE org_id = $1 AND user_id = $2;

-- name: RemoveOrgMember :execrows
DELETE FROM org_members WHERE org_id = $1 AND user_id = $2;

-- name: LockOrgOwners :exec
-- La fila de la organización, antes de contar sus dueñas para quitar una (ver BajaBloquearOrgs).
SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE;

-- El cerrojo de acceso (internal/accounts/acceso.go): las filas de las organizaciones dadas y de las de los proyectos dados,
-- siempre en el mismo orden. Es la misma fila y la misma fuerza que LockOrgForQuota y LockOrgOwners.
-- name: LockOrgsForAccess :many
SELECT o.id FROM organizations o
WHERE o.id = ANY(sqlc.arg(orgs)::uuid[]) OR o.id IN (SELECT p.org_id FROM projects p WHERE p.id = ANY(sqlc.arg(projects)::uuid[]))
ORDER BY o.id FOR NO KEY UPDATE;

-- Lo que les queda en la organización a las cuentas expulsadas (`ids`) o emitido por `user_id`: tiene que ser cero.
-- name: CountAccessLeft :one
SELECT (
      (SELECT count(*) FROM org_members m WHERE m.org_id = sqlc.arg(org_id)::uuid AND m.user_id = ANY(sqlc.arg(ids)::uuid[]))
    + (SELECT count(*) FROM team_members t WHERE t.org_id = sqlc.arg(org_id)::uuid AND t.user_id = ANY(sqlc.arg(ids)::uuid[]))
    + (SELECT count(*) FROM project_roles r WHERE r.org_id = sqlc.arg(org_id)::uuid AND r.user_id = ANY(sqlc.arg(ids)::uuid[])
           AND NOT (sqlc.arg(keep_roles)::boolean AND r.user_id = sqlc.arg(user_id)::uuid))
    + (SELECT count(*) FROM runners w WHERE w.org_id = sqlc.arg(org_id)::uuid AND w.owner_user_id = sqlc.arg(user_id)::uuid AND w.revoked_at IS NULL)
    + (SELECT count(*) FROM org_invitations i WHERE i.org_id = sqlc.arg(org_id)::uuid AND i.created_by = sqlc.arg(user_id)::uuid AND i.used_at IS NULL AND i.revoked_at IS NULL)
    + (SELECT count(*) FROM scim_tokens s WHERE s.org_id = sqlc.arg(org_id)::uuid AND s.created_by = sqlc.arg(user_id)::uuid AND s.revoked_at IS NULL)
    + (SELECT count(*) FROM org_member_invites v WHERE v.org_id = sqlc.arg(org_id)::uuid AND v.user_id = ANY(sqlc.arg(ids)::uuid[]) AND v.outcome IS NULL)
    + (SELECT count(*) FROM trust_policies c WHERE c.org_id = sqlc.arg(org_id)::uuid AND c.expires_at > now()
           AND (c.created_by = sqlc.arg(user_id)::uuid OR c.agent_id = ANY(sqlc.arg(ids)::uuid[])))
    + (SELECT count(*) FROM api_tokens k WHERE k.revoked_at IS NULL AND k.user_id = ANY(sqlc.arg(ids)::uuid[])
           AND k.project_ids && (SELECT coalesce(array_agg(p.id), '{}'::uuid[]) FROM projects p WHERE p.org_id = sqlc.arg(org_id)::uuid))
    + (SELECT count(*) FROM oauth_grants g WHERE g.revoked_at IS NULL AND g.user_id = ANY(sqlc.arg(ids)::uuid[])
           AND (sqlc.arg(org_id)::uuid = ANY(g.org_ids)
                OR g.project_ids && (SELECT coalesce(array_agg(p.id), '{}'::uuid[]) FROM projects p WHERE p.org_id = sqlc.arg(org_id)::uuid)))
    + (SELECT count(*) FROM oauth_codes c WHERE c.used_at IS NULL AND c.user_id = ANY(sqlc.arg(ids)::uuid[])
           AND (sqlc.arg(org_id)::uuid = ANY(c.org_ids)
                OR c.project_ids && (SELECT coalesce(array_agg(p.id), '{}'::uuid[]) FROM projects p WHERE p.org_id = sqlc.arg(org_id)::uuid)))
)::bigint AS quedan;

-- El cerrojo de una cuenta (internal/accounts/acceso.go): asesor, no de fila, para no cruzarse con quien actualiza la
-- cuenta. Dar algo lo toma compartido (quien actúa y quien recibe); desactivar, suspender y borrar, exclusivo.
-- name: LockAccountGiving :exec
SELECT pg_advisory_xact_lock_shared(hashtextextended('jighub:acceso:' || current_schema() || ':' || sqlc.arg(id)::uuid::text, 0));

-- name: LockAccountClosing :exec
SELECT pg_advisory_xact_lock(hashtextextended('jighub:acceso:' || current_schema() || ':' || sqlc.arg(id)::uuid::text, 0));

-- name: CountOrgOwners :one
SELECT count(*) FROM org_members m JOIN users u ON u.id = m.user_id
WHERE m.org_id = $1 AND m.role = 'owner' AND u.disabled_at IS NULL;

-- ---- invitaciones ----

-- name: CreateInvitation :one
INSERT INTO org_invitations (org_id, role, note, token_hash, created_by, expires_at, project_id, crea_cuentas, access_expires_at, max_uses)
VALUES ($1, $2, $3, $4, $5, $6, sqlc.narg(project_id), sqlc.arg(crea_cuentas), sqlc.narg(access_expires_at), sqlc.arg(max_uses)) RETURNING *;

-- El enlace pendiente de un secreto, en una organización que no está cerrada. Si quien lo creó aún puede dar ese rol y si la
-- cuenta que lo mira puede usarlo lo decide accounts.FindLink.
-- name: FindInvitation :one
SELECT i.* FROM org_invitations i
WHERE i.token_hash = ANY(sqlc.arg(hashes)::bytea[]) AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > now()
    AND (i.access_expires_at IS NULL OR i.access_expires_at > now())
    AND NOT EXISTS (SELECT 1 FROM account_suspensions s WHERE s.hidden->'closed' @> to_jsonb(i.org_id));

-- La cuenta recién creada con el enlace se lo queda: nadie más lo usa, y lo que da se acepta a mano.
-- name: ClaimInvitation :execrows
UPDATE org_invitations SET claimed_by = sqlc.arg(user_id)::uuid
WHERE id = $1 AND claimed_by IS NULL AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now();

-- used_at se pone al gastar el último uso: hasta entonces el enlace sigue pendiente.
-- name: UseInvitation :execrows
UPDATE org_invitations SET uses = uses + 1, used_at = CASE WHEN uses + 1 >= max_uses THEN now() END, used_by = sqlc.arg(used_by)::uuid
WHERE id = $1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now()
    AND (access_expires_at IS NULL OR access_expires_at > now())
    AND (claimed_by IS NULL OR claimed_by = sqlc.arg(used_by)::uuid);

-- name: AddInvitationUse :execrows
INSERT INTO org_invitation_uses (invitation_id, user_id, org_id) VALUES (sqlc.arg(invitation_id), sqlc.arg(user_id), sqlc.arg(org_id))
ON CONFLICT DO NOTHING;

-- name: ListInvitationJoiners :many
SELECT u.handle FROM org_invitation_uses x JOIN users u ON u.id = x.user_id WHERE x.invitation_id = $1 ORDER BY x.used_at, u.handle;

-- Los enlaces de la organización (project_id nulo) o de un proyecto, también los gastados y anulados: se ve quién entró.
-- name: ListLinksWithUses :many
SELECT i.id, i.role, i.note, i.created_at, i.expires_at, i.access_expires_at, i.revoked_at, i.used_at, i.max_uses, i.uses, coalesce(c.handle, '')::text AS created_handle,
    ARRAY(SELECT u.handle FROM org_invitation_uses x JOIN users u ON u.id = x.user_id WHERE x.invitation_id = i.id ORDER BY x.used_at, u.handle)::text[] AS joined
FROM org_invitations i LEFT JOIN users c ON c.id = i.created_by
WHERE i.org_id = sqlc.arg(org_id) AND i.project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid
ORDER BY i.created_at DESC LIMIT 200;

-- Los enlaces pendientes de la organización (project_id nulo) o de uno de sus proyectos.
-- name: ListInvitations :many
SELECT i.*, coalesce(c.handle, '')::text AS created_handle, coalesce(k.handle, '')::text AS claimed_handle
FROM org_invitations i
LEFT JOIN users c ON c.id = i.created_by
LEFT JOIN users k ON k.id = i.claimed_by
WHERE i.org_id = $1 AND i.project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid
    AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > now()
    AND (i.access_expires_at IS NULL OR i.access_expires_at > now())
ORDER BY i.created_at DESC;

-- Los que caducaron hace poco sin usarse ni anularse: la lista dice cuál y cuándo.
-- name: ListExpiredInvitations :many
SELECT i.*, coalesce(c.handle, '')::text AS created_handle, coalesce(k.handle, '')::text AS claimed_handle
FROM org_invitations i
LEFT JOIN users c ON c.id = i.created_by
LEFT JOIN users k ON k.id = i.claimed_by
WHERE i.org_id = $1 AND i.project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid
    AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at <= now() AND i.expires_at > now() - interval '30 days'
    AND (i.access_expires_at IS NULL OR i.access_expires_at > now())
ORDER BY i.expires_at DESC LIMIT 20;

-- El que se va a cambiar por uno nuevo: sin usar del todo ni anular, caducado o no.
-- name: GetOpenLink :one
SELECT * FROM org_invitations
WHERE id = $1 AND org_id = $2 AND project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid AND used_at IS NULL AND revoked_at IS NULL;

-- Anula el que se cambia solo si sigue con los usos que se leyeron.
-- name: ReplaceInvitation :execrows
UPDATE org_invitations SET revoked_at = now()
WHERE id = $1 AND org_id = $2 AND project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid AND used_at IS NULL AND revoked_at IS NULL
    AND uses = sqlc.arg(uses);

-- Cuándo vence cada enlace pendiente de la organización, proyectos incluidos: para el tope y para decir cuándo vuelve a caber.
-- name: ListPendingLinkExpiries :many
SELECT expires_at FROM org_invitations
WHERE org_id = $1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now()
ORDER BY expires_at;

-- name: RevokeInvitation :execrows
UPDATE org_invitations SET revoked_at = now()
WHERE id = $1 AND org_id = $2 AND project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid AND used_at IS NULL AND revoked_at IS NULL;

-- Los enlaces que nadie ha tomado no van atados a una cuenta: quien se va expulsado puede guardar cualquiera.
-- name: RevokeUnclaimedLinks :execrows
UPDATE org_invitations SET revoked_at = now()
WHERE org_id = $1 AND claimed_by IS NULL AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now();

-- name: RevokeUnclaimedProjectLinks :execrows
UPDATE org_invitations SET revoked_at = now()
WHERE org_id = sqlc.arg(org_id) AND project_id = sqlc.arg(project)::uuid AND claimed_by IS NULL AND used_at IS NULL
    AND revoked_at IS NULL AND expires_at > now();

-- Al desactivar o suspender: los de sus organizaciones y los de los proyectos donde tiene un acceso (en mantenimiento).
-- name: RevokeUnclaimedLinksReaching :execrows
UPDATE org_invitations i SET revoked_at = now()
WHERE i.claimed_by IS NULL AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > now() AND (
    EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = i.org_id AND m.user_id = sqlc.arg(user_id)::uuid)
    OR i.project_id IN (SELECT r.project_id FROM project_roles_live r WHERE r.user_id = sqlc.arg(user_id)::uuid));

-- name: DirectProjectRole :one
SELECT role FROM project_roles_live WHERE project_id = sqlc.arg(project)::uuid AND user_id = sqlc.arg(member)::uuid;

-- ---- equipos ----

-- name: CreateTeam :one
INSERT INTO teams (org_id, slug, name, description) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: GetTeamBySlug :one
SELECT * FROM teams WHERE org_id = $1 AND slug = $2;

-- name: GetTeam :one
SELECT * FROM teams WHERE id = $1;

-- name: UpdateTeam :exec
-- El nombre visible y la descripción; el nombre corto no cambia, que es por el que se le menciona.
UPDATE teams SET name = sqlc.arg(name), description = sqlc.arg(description) WHERE id = sqlc.arg(id) AND org_id = sqlc.arg(org_id);

-- name: ListTeamIDsOfMember :many
-- Los equipos en los que alguien está directamente, en una organización.
SELECT tm.team_id FROM team_members tm WHERE tm.org_id = sqlc.arg(org_id) AND tm.user_id = sqlc.arg(user_id);

-- name: ListTeams :many
SELECT t.id, t.org_id, t.slug, t.name, t.description, t.created_at, t.parent_team_id,
       (SELECT count(*) FROM team_members tm WHERE tm.team_id = t.id)::int AS members
FROM teams t WHERE t.org_id = $1 ORDER BY t.name;

-- name: DeleteTeam :execrows
DELETE FROM teams WHERE id = $1 AND org_id = $2;

-- name: ListTeamProjectRoles :many
-- Lo que recibe quien entra al equipo: lo suyo y lo que hereda de sus antepasados.
SELECT r.project_id, r.role FROM team_lineage l JOIN project_roles_live r ON r.team_id = l.ancestor_id
WHERE l.team_id = sqlc.arg(team_id)::uuid;

-- name: SetTeamParent :exec
UPDATE teams SET parent_team_id = sqlc.narg(parent)::uuid WHERE id = sqlc.arg(id)::uuid AND org_id = sqlc.arg(org_id)::uuid;

-- name: ListTeamAccess :many
-- Los proyectos a los que llega el equipo y de dónde: dado a él (direct) o a un antepasado (from_slug).
SELECT r.project_id, r.role, p.slug AS project_slug, p.name AS project_name, t.slug AS from_slug, t.name AS from_name,
       (l.distance = 0)::boolean AS direct
FROM team_lineage l
JOIN project_roles_live r ON r.team_id = l.ancestor_id
JOIN projects p ON p.id = r.project_id
JOIN teams t ON t.id = l.ancestor_id
WHERE l.team_id = sqlc.arg(team_id)::uuid
ORDER BY p.slug, l.distance;

-- name: ListTeamReachMembers :many
-- Quien recibe lo que se le da al equipo: sus miembros y los de sus subequipos.
SELECT u.id, u.handle, u.display_name, u.kind FROM users u
WHERE u.id IN (SELECT r.user_id FROM team_reach r WHERE r.team_id = sqlc.arg(team_id)::uuid)
ORDER BY u.handle;

-- name: ListSubteamMembers :many
-- Quien llega solo por un subequipo, con uno de los subequipos por los que llega.
SELECT DISTINCT ON (u.handle) u.id, u.handle, u.display_name, u.kind, t.slug AS via_slug, t.name AS via_name
FROM team_reach r JOIN users u ON u.id = r.user_id JOIN teams t ON t.id = r.member_of
WHERE r.team_id = sqlc.arg(team_id)::uuid
  AND NOT EXISTS (SELECT 1 FROM team_members d WHERE d.team_id = sqlc.arg(team_id)::uuid AND d.user_id = r.user_id)
ORDER BY u.handle, t.slug;

-- name: ListProviderFedTeams :many
-- El equipo y los subequipos suyos que llena el proveedor de identidad (SCIM): quienes él ponga ahí heredan lo de arriba.
SELECT t.id, t.slug, t.name
FROM team_lineage l
JOIN scim_resources r ON r.org_id = l.org_id AND r.team_id = l.team_id AND r.kind = 'group'
JOIN teams t ON t.id = l.team_id
WHERE l.ancestor_id = sqlc.arg(team_id)::uuid
ORDER BY t.name, t.id;

-- name: AddTeamMember :exec
INSERT INTO team_members (team_id, org_id, user_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: AddDirectoryTeamMember :exec
INSERT INTO team_members (team_id, org_id, user_id, from_directory) VALUES ($1, $2, $3, true)
ON CONFLICT (team_id, user_id) DO UPDATE SET from_directory = true;

-- name: MarkTeamMembersFromDirectory :exec
UPDATE team_members SET from_directory = true WHERE team_id = sqlc.arg(team_id) AND user_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: TeamMemberFromDirectory :one
SELECT EXISTS (SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2 AND from_directory);

-- name: RemoveTeamMember :execrows
DELETE FROM team_members WHERE team_id = $1 AND user_id = $2;

-- name: ListTeamMembers :many
SELECT u.id, u.handle, u.display_name, u.kind, tm.maintainer, tm.from_directory FROM team_members tm JOIN users u ON u.id = tm.user_id
WHERE tm.team_id = $1 ORDER BY u.handle;

-- ---- acceso por proyecto ----

-- name: CreateProject :one
INSERT INTO projects (org_id, slug, name, description, jigd_project, visibility, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *;

-- name: UpdateProjectInfo :one
UPDATE projects SET name = $2, description = $3 WHERE id = $1 RETURNING *;

-- name: SetProjectVisibility :one
UPDATE projects SET visibility = $2 WHERE id = $1 RETURNING *;

-- name: SetProjectUserRole :exec
INSERT INTO project_roles (org_id, project_id, user_id, role, created_by) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (project_id, user_id) WHERE user_id IS NOT NULL DO UPDATE SET role = EXCLUDED.role;

-- name: SetProjectTeamRole :exec
INSERT INTO project_roles (org_id, project_id, team_id, role, created_by) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (project_id, team_id) WHERE team_id IS NOT NULL DO UPDATE SET role = EXCLUDED.role;

-- name: DeleteProjectRole :one
-- Devuelve de quién era (nulo: de un equipo), también si ya estaba vencido: hay que cortar lo que se apoyaba en él.
DELETE FROM project_roles WHERE id = $1 AND project_id = $2 RETURNING user_id;

-- name: ListProjectRoles :many
SELECT pr.id, pr.role, pr.created_at, pr.expires_at, pr.next_role, pr.user_id, pr.team_id,
       coalesce(u.handle, '')::text AS user_handle, coalesce(u.display_name, '')::text AS user_name, coalesce(u.kind, '')::text AS user_kind,
       coalesce(t.slug, '')::text AS team_slug, coalesce(t.name, '')::text AS team_name
FROM project_roles_live pr LEFT JOIN users u ON u.id = pr.user_id LEFT JOIN teams t ON t.id = pr.team_id
WHERE pr.project_id = $1 ORDER BY (pr.team_id IS NOT NULL), u.handle, t.slug;

-- name: RolesOfUserOnProject :many
SELECT pr.role FROM project_roles_live pr WHERE pr.project_id = $1 AND pr.user_id = $2
UNION ALL
SELECT pr.role FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id WHERE pr.project_id = $1 AND tm.user_id = $2;

-- name: CountDirectProjectRoles :one
SELECT count(*) FROM project_roles_live WHERE project_id = sqlc.arg(project)::uuid AND user_id = sqlc.arg(member)::uuid;

-- name: DeleteDirectProjectRoles :execrows
DELETE FROM project_roles WHERE project_id = sqlc.arg(project)::uuid AND user_id IN (
    SELECT u.id FROM users u WHERE u.id = sqlc.arg(member)::uuid OR u.responsible_user_id = sqlc.arg(member)::uuid);

-- name: ListProjectsVisibleTo :many
SELECT p.* FROM projects p
WHERE p.visibility = 'public'
   OR (p.visibility = 'internal' AND EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = $1))
   OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = $1 AND m.role = 'owner')
   OR EXISTS (SELECT 1 FROM project_roles_live pr WHERE pr.project_id = p.id AND pr.user_id = $1)
   OR EXISTS (SELECT 1 FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id WHERE pr.project_id = p.id AND tm.user_id = $1)
ORDER BY p.name;

-- ListProjectsVisibleTo limitada a unos identificadores: la visibilidad de una página entera en una sola consulta. `everyone` es
-- quien administra la instalación; sin cuenta (user_id en ceros) quedan los públicos.
-- name: ListProjectsVisibleAmong :many
SELECT p.* FROM projects p
WHERE p.id = ANY(sqlc.arg(ids)::uuid[])
  AND (sqlc.arg(everyone)::boolean OR p.visibility = 'public'
   OR (p.visibility = 'internal' AND EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = sqlc.arg(user_id)::uuid))
   OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner')
   OR EXISTS (SELECT 1 FROM project_roles_live pr WHERE pr.project_id = p.id AND pr.user_id = sqlc.arg(user_id)::uuid)
   OR EXISTS (SELECT 1 FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id WHERE pr.project_id = p.id AND tm.user_id = sqlc.arg(user_id)::uuid))
ORDER BY p.name;

-- name: ListOrgSlugsOfProjects :many
SELECT p.id, o.slug AS org_slug FROM projects p JOIN organizations o ON o.id = p.org_id WHERE p.id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ListPublicProjects :many
SELECT * FROM projects WHERE visibility = 'public' ORDER BY name;

-- Las tres de abajo son ListProjectsVisibleTo, ListPublicProjects y ListAllProjects de a tandas, en orden de organización y
-- proyecto: quien cambie una condición de visibilidad la cambia en las tres (también en ListProjectsVisibleAmong y en ListProjectsVisibleWithActivity, de perfiles.sql).

-- name: PageProjectsVisibleTo :many
SELECT p.* FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE (o.slug COLLATE "C", p.slug COLLATE "C") > (sqlc.arg(after_org)::text, sqlc.arg(after_slug)::text)
  AND (p.visibility = 'public'
   OR (p.visibility = 'internal' AND EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = sqlc.arg(user_id)::uuid))
   OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner')
   OR EXISTS (SELECT 1 FROM project_roles_live pr WHERE pr.project_id = p.id AND pr.user_id = sqlc.arg(user_id)::uuid)
   OR EXISTS (SELECT 1 FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id WHERE pr.project_id = p.id AND tm.user_id = sqlc.arg(user_id)::uuid))
ORDER BY o.slug COLLATE "C", p.slug COLLATE "C"
LIMIT sqlc.arg(max_rows);

-- name: PagePublicProjects :many
SELECT p.* FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE (o.slug COLLATE "C", p.slug COLLATE "C") > (sqlc.arg(after_org)::text, sqlc.arg(after_slug)::text) AND p.visibility = 'public'
ORDER BY o.slug COLLATE "C", p.slug COLLATE "C"
LIMIT sqlc.arg(max_rows);

-- ---- identidades externas ----

-- name: GetIdentity :one
SELECT * FROM identities WHERE provider = $1 AND subject = $2;

-- name: CreateIdentity :one
INSERT INTO identities (user_id, provider, subject, login, email, email_verified, display_name, avatar_url)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING *;

-- name: ListIdentities :many
SELECT * FROM identities WHERE user_id = $1 ORDER BY created_at;

-- name: TouchIdentity :exec
UPDATE identities SET last_login_at = now(), login = $2, email = $3, email_verified = $4, avatar_url = $5 WHERE id = $1;

-- name: DeleteIdentity :execrows
DELETE FROM identities WHERE id = $1 AND user_id = $2;

-- name: CountSignInMethods :one
SELECT ((SELECT count(*) FROM webauthn_credentials w WHERE w.user_id = $1) + (SELECT count(*) FROM identities i WHERE i.user_id = $1))::int;

-- name: DeleteCredentialOf :execrows
DELETE FROM webauthn_credentials WHERE credential_id = $1 AND user_id = $2;

-- ---- tokens de grano fino ----

-- name: CreateToken :one
INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, project_ids, created_by, expires_at, rotated_from, deploy_environments)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *;

-- name: GetTokenByHash :one
SELECT t.*, u.handle AS owner_handle, u.kind AS owner_kind, u.disabled_at AS owner_disabled_at, u.is_instance_admin AS owner_admin
FROM api_tokens t JOIN users u ON u.id = t.user_id
WHERE t.token_hash = $1 AND t.revoked_at IS NULL AND t.expires_at > now() AND u.quarantined_at IS NULL;

-- name: GetToken :one
SELECT * FROM api_tokens WHERE id = $1;

-- name: ListTokensOfUser :many
SELECT * FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL ORDER BY created_at DESC;

-- name: RevokeToken :execrows
UPDATE api_tokens SET revoked_at = now(), revoked_by = $3 WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL;

-- name: ShortenTokenExpiry :exec
UPDATE api_tokens SET expires_at = LEAST(expires_at, $2) WHERE id = $1;

-- name: TouchToken :exec
UPDATE api_tokens SET last_used_at = now(), last_used_ip = $2
WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');

-- ---- claves de firma ----

-- name: ListSigningKeys :many
SELECT * FROM signing_keys WHERE drop_at IS NULL OR drop_at > now() ORDER BY created_at DESC;

-- name: InsertSigningKey :exec
INSERT INTO signing_keys (kid, alg, public_key, private_wrapped) VALUES ($1, $2, $3, $4);

-- name: RetireSigningKeys :exec
UPDATE signing_keys AS v SET retire_at = now(), drop_at = $2 WHERE v.retire_at IS NULL AND v.kid <> $1
    -- Solo las anteriores: dos procesos rotando a la vez nunca se retiran la clave el uno al otro.
    AND v.created_at <= (SELECT n.created_at FROM signing_keys n WHERE n.kid = $1);

-- name: DropOtherSigningKeys :exec
-- Clave comprometida: nada anterior sigue publicado, tampoco lo ya retirado.
UPDATE signing_keys AS v SET retire_at = COALESCE(v.retire_at, now()), drop_at = now()
WHERE v.kid <> $1 AND (v.drop_at IS NULL OR v.drop_at > now())
    AND v.created_at <= (SELECT n.created_at FROM signing_keys n WHERE n.kid = $1);

-- ---- auditoría (solo escritura) ----

-- name: InsertAudit :exec
INSERT INTO audit_events (org_id, actor_id, actor_kind, on_behalf_of, action, resource_kind, resource_id, result, ip, token_id, detail)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11);

-- El mismo hecho sobre muchos recursos en una sola sentencia; cada uno con su detalle (audit.WriteEach).
-- name: InsertAuditEach :exec
INSERT INTO audit_events (org_id, actor_id, actor_kind, on_behalf_of, action, resource_kind, resource_id, result, ip, token_id, detail)
SELECT sqlc.narg(org_id), sqlc.narg(actor_id), sqlc.arg(actor_kind), sqlc.narg(on_behalf_of), sqlc.arg(action), sqlc.arg(resource_kind),
       unnest(sqlc.arg(resource_ids)::text[]), sqlc.arg(result), sqlc.arg(ip), sqlc.narg(token_id), unnest(sqlc.arg(details)::text[])::jsonb;

-- name: EnsureAuditPartition :exec
SELECT jighub_audit_ensure_partition($1::date);

-- name: SetInstanceAdmin :exec
UPDATE users SET is_instance_admin = $2 WHERE id = $1;

-- name: ListProjectAccessOfUser :many
SELECT p.id AS project_id, p.slug AS project_slug, p.name AS project_name, o.slug AS org_slug, pr.role AS role, 'directo'::text AS via, pr.expires_at
FROM project_roles_live pr JOIN projects p ON p.id = pr.project_id JOIN organizations o ON o.id = p.org_id
WHERE pr.user_id = $1
UNION ALL
SELECT p.id, p.slug, p.name, o.slug, pr.role,
       ('equipo ' || m.slug || CASE WHEN m.id = t.id THEN '' ELSE ', heredado de ' || t.slug END)::text, pr.expires_at
FROM project_roles_live pr
JOIN team_reach tm ON tm.team_id = pr.team_id JOIN teams t ON t.id = pr.team_id JOIN teams m ON m.id = tm.member_of
JOIN projects p ON p.id = pr.project_id JOIN organizations o ON o.id = p.org_id
WHERE tm.user_id = $1
ORDER BY 4, 2;

-- name: CountOrgProjects :one
SELECT count(*)::int FROM projects WHERE org_id = $1;

-- name: ListPublicCopies :many
-- Las copias públicas de un proyecto, y las copias de estas, estén donde estén (con rls.Maintenance): las que bajan con él.
WITH RECURSIVE copias AS (
    SELECT c.id, c.org_id, c.slug, c.jigd_project, c.visibility FROM projects c WHERE c.origin_project_id = sqlc.arg(origin_id)::uuid
    UNION
    SELECT p.id, p.org_id, p.slug, p.jigd_project, p.visibility FROM projects p JOIN copias ON p.origin_project_id = copias.id
)
SELECT id, org_id, slug, jigd_project FROM copias WHERE visibility = 'public';

-- ---- dueña solo con su consentimiento, y qué organizaciones salen en el perfil ----

-- name: OfferOrgOwnership :exec
-- owner_offered_at es desde cuándo está pendiente: proponer otra vez no la mueve (de ella sale la clave del aviso).
UPDATE org_members SET owner_offered_at = coalesce(owner_offered_at, now()), owner_offered_by = sqlc.arg(offered_by)::uuid
 WHERE org_id = sqlc.arg(org_id)::uuid AND user_id = sqlc.arg(user_id)::uuid AND role <> 'owner';

-- name: ClearOwnerOffer :exec
UPDATE org_members SET owner_offered_at = NULL, owner_offered_by = NULL WHERE org_id = $1 AND user_id = $2;

-- name: GetOwnerOffer :one
SELECT role, owner_offered_by, owner_offered_at FROM org_members WHERE org_id = $1 AND user_id = $2 AND owner_offered_at IS NOT NULL;

-- Aceptar es consentir: deja de contar como alguien sumado sin preguntar.
-- name: AcceptOwnerOffer :execrows
UPDATE org_members SET role = 'owner', owner_offered_at = NULL, owner_offered_by = NULL, unaccepted = false
 WHERE org_id = $1 AND user_id = $2 AND owner_offered_at IS NOT NULL;

-- name: SetOrgOnProfile :execrows
UPDATE org_members SET on_profile = $3 WHERE org_id = $1 AND user_id = $2;

-- name: ListMyOrgFlags :many
SELECT m.org_id, m.on_profile, (m.owner_offered_at IS NOT NULL)::boolean AS owner_offered,
       coalesce(u.handle, '')::text AS offered_by
  FROM org_members m LEFT JOIN users u ON u.id = m.owner_offered_by
 WHERE m.user_id = $1;

-- name: ListOrgsOnProfile :many
SELECT o.id, o.slug, o.name
  FROM organizations o JOIN org_members m ON m.org_id = o.id
 WHERE m.user_id = $1 AND m.on_profile
 ORDER BY o.name;
