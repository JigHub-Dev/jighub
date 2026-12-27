-- Lecturas de una vez para «lo que espera por mí» (internal/esperapormi): lo que las páginas de un proyecto preguntan de uno en uno.

-- name: RolesOfUserOnProjects :many
-- Como RolesOfUserOnProject, en muchos proyectos (authz.Tanda).
SELECT pr.project_id, pr.role FROM project_roles_live pr WHERE pr.project_id = ANY(sqlc.arg(projects)::uuid[]) AND pr.user_id = sqlc.arg(member)::uuid
UNION ALL
SELECT pr.project_id, pr.role FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id
WHERE pr.project_id = ANY(sqlc.arg(projects)::uuid[]) AND tm.user_id = sqlc.arg(member)::uuid;

-- name: CustomPermissionsOfUserOnProjects :many
-- Como CustomPermissionsOfUserOnProject, en muchos proyectos (authz.Tanda).
SELECT DISTINCT v.project_id, unnest(c.permissions)::text AS permission
FROM project_roles_live v
JOIN org_custom_roles c ON c.id = v.custom_role_id AND c.org_id = v.org_id AND c.base_role = v.role
WHERE v.project_id = ANY(sqlc.arg(projects)::uuid[])
  AND (v.user_id = sqlc.arg(member)::uuid
       OR v.team_id IN (SELECT tm.team_id FROM team_reach tm WHERE tm.user_id = sqlc.arg(member)::uuid));

-- name: QueueWaitingProjects :many
-- Los proyectos con algo libre en la cola desde antes de `before`, el que más lleva primero: solo ahí puede haber un issue que
-- nadie toma (issues.QueueUnmatched decide cuál).
SELECT i.project_id FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE i.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND i.state = 'open' AND q.holder = '' AND q.added_at <= sqlc.arg(before)::timestamptz
GROUP BY i.project_id
ORDER BY min(q.added_at), i.project_id;

-- name: AgentsWithFileLimit :many
-- Los agentes con tope de archivos por cambio: solo esos pueden estar detenidos esperando a una persona (topesagente).
SELECT agent_id FROM agent_limits WHERE agent_id = ANY(sqlc.arg(agents)::uuid[]) AND max_files IS NOT NULL;

-- name: IssuesLinkedFromProposals :many
-- Los enlaces puestos a mano de una propuesta a un issue de su proyecto.
SELECT project_id, subject_key, target_key FROM conv_links
WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND subject_kind = 'proposal' AND subject_key = ANY(sqlc.arg(numbers)::text[])
  AND target_project_id = project_id AND target_kind = 'issue' AND rel IN ('fixes', 'relates')
ORDER BY project_id, subject_key, (rel <> 'fixes'), id;

-- name: ProposalDescriptions :many
SELECT project_id, subject_key, body FROM conv_comments
WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND subject_kind = 'proposal' AND subject_key = ANY(sqlc.arg(numbers)::text[])
  AND role = 'description' AND deleted_at IS NULL AND pending_by IS NULL;

-- name: ListProjectsByID :many
SELECT * FROM projects WHERE id = ANY(sqlc.arg(project_ids)::uuid[]);

-- name: ListIncidentOwnersIn :many
-- Quién tiene cada incidente de principal en esos proyectos.
SELECT * FROM incident_owners WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND trunk = '';
