-- Autocompletar `@` y `#` en las cajas de texto (docs/diseno/AUTOCOMPLETAR.md). Quién puede ver a quién se decide en Go
-- (internal/web/autocompletar.go): aquí solo se acota a este proyecto, su organización y el sujeto donde se escribe.

-- name: MentionParticipants :many
-- Quien ya está en la conversación: autores de sus comentarios (no los de una revisión por lotes sin enviar), quien abrió el
-- issue o la propuesta y los asignados.
SELECT u.* FROM users u
WHERE u.disabled_at IS NULL
  AND (lower(u.handle) LIKE sqlc.arg(pattern)::text
       OR translate(lower(u.display_name), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE sqlc.arg(pattern)::text)
  AND u.id IN (
    SELECT c.author_id FROM conv_comments c
    WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text
      AND c.subject_key = sqlc.arg(subject_key)::text AND c.author_id IS NOT NULL AND c.pending_by IS NULL AND c.deleted_at IS NULL
    UNION
    SELECT i.author_id FROM issues i
    WHERE sqlc.arg(subject_kind)::text = 'issue' AND i.project_id = sqlc.arg(project_id)::uuid
      AND i.number::text = sqlc.arg(subject_key)::text AND i.author_id IS NOT NULL
    UNION
    SELECT a.user_id FROM issue_assignees a JOIN issues i ON i.id = a.issue_id
    WHERE sqlc.arg(subject_kind)::text = 'issue' AND i.project_id = sqlc.arg(project_id)::uuid
      AND i.number::text = sqlc.arg(subject_key)::text AND a.user_id IS NOT NULL
    UNION
    SELECT p.author_id FROM proposals p
    WHERE sqlc.arg(subject_kind)::text = 'proposal' AND p.project_id = sqlc.arg(project_id)::uuid
      AND p.number::text = sqlc.arg(subject_key)::text AND p.author_id IS NOT NULL
  )
ORDER BY (lower(u.handle) LIKE sqlc.arg(prefix)::text) DESC, u.handle
LIMIT sqlc.arg(max_rows);

-- name: MentionMembers :many
-- Con rol en el proyecto (directo o por equipo) y, si with_org, también las personas de la organización.
SELECT u.* FROM users u
WHERE u.disabled_at IS NULL
  AND (lower(u.handle) LIKE sqlc.arg(pattern)::text
       OR translate(lower(u.display_name), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE sqlc.arg(pattern)::text)
  AND u.id IN (
    SELECT pr.user_id FROM project_roles_live pr WHERE pr.project_id = sqlc.arg(project_id)::uuid AND pr.user_id IS NOT NULL
    UNION
    SELECT tm.user_id FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id
    WHERE pr.project_id = sqlc.arg(project_id)::uuid
    UNION
    SELECT om.user_id FROM org_members om WHERE sqlc.arg(with_org)::boolean AND om.org_id = sqlc.arg(org_id)::uuid
  )
ORDER BY (lower(u.handle) LIKE sqlc.arg(prefix)::text) DESC, u.kind DESC, u.handle
LIMIT sqlc.arg(max_rows);

-- name: MentionTeams :many
-- Equipos de la organización por su identificador o su nombre. Quién puede verlos se decide en Go.
SELECT slug, name FROM teams
WHERE org_id = sqlc.arg(org_id)::uuid
  AND (slug LIKE sqlc.arg(pattern)::text
       OR translate(lower(name), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE sqlc.arg(pattern)::text)
ORDER BY (slug LIKE sqlc.arg(prefix)::text) DESC, slug
LIMIT sqlc.arg(max_rows);

-- name: MentionAgents :many
-- Agentes que han entrado cambios en el proyecto: una mención les avisa aunque no tengan cuenta.
SELECT DISTINCT agent FROM trunk_index
WHERE project_id = sqlc.arg(project_id)::uuid AND agent LIKE sqlc.arg(pattern)::text
ORDER BY agent
LIMIT sqlc.arg(max_rows);

-- name: MentionIssues :many
SELECT number, title, state FROM issues
WHERE project_id = sqlc.arg(project_id)::uuid
  AND (translate(lower(title), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE sqlc.arg(pattern)::text
       OR number::text LIKE sqlc.arg(number_prefix)::text)
ORDER BY (number::text = sqlc.arg(exact)::text) DESC, (state = 'open') DESC, number DESC
LIMIT sqlc.arg(max_rows);

-- name: MentionProposals :many
SELECT number, title, state FROM proposals
WHERE project_id = sqlc.arg(project_id)::uuid
  AND (translate(lower(title), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE sqlc.arg(pattern)::text
       OR number::text LIKE sqlc.arg(number_prefix)::text)
ORDER BY (number::text = sqlc.arg(exact)::text) DESC, (state = 'open') DESC, number DESC
LIMIT sqlc.arg(max_rows);
