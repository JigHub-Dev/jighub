-- name: ListProjectsTiedTo :many
-- De estos proyectos, aquellos con los que la cuenta tiene algo propio: es de su organización o tiene un rol, directo o por
-- equipo. Recorta a quién hay que preguntar si es miembro; la regla sigue siendo la de authz.Member.
SELECT p.id FROM projects p
WHERE p.id = ANY(sqlc.arg(ids)::uuid[])
  AND (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = sqlc.arg(member)::uuid)
    OR EXISTS (SELECT 1 FROM project_roles_live pr WHERE pr.project_id = p.id AND pr.user_id = sqlc.arg(member)::uuid)
    OR EXISTS (SELECT 1 FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id
               WHERE pr.project_id = p.id AND tm.user_id = sqlc.arg(member)::uuid));

-- name: ListInicioProjects :many
-- Lo que Inicio pregunta de todos sus proyectos, en una lectura: con cuáles tiene la cuenta algo propio (ListProjectsTiedTo,
-- la misma regla) y en cuáles ha habido un suceso de ese tipo desde entonces, que van delante.
SELECT p.id,
  (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = sqlc.arg(member)::uuid)
    OR EXISTS (SELECT 1 FROM project_roles_live pr WHERE pr.project_id = p.id AND pr.user_id = sqlc.arg(member)::uuid)
    OR EXISTS (SELECT 1 FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id
               WHERE pr.project_id = p.id AND tm.user_id = sqlc.arg(member)::uuid))::boolean AS tied,
  EXISTS (SELECT 1 FROM events e WHERE e.project_id = p.id AND e.kind = sqlc.arg(kind)::text AND e.created_at > sqlc.arg(since)::timestamptz)::boolean AS moved
FROM projects p
WHERE p.id = ANY(sqlc.arg(ids)::uuid[]);
