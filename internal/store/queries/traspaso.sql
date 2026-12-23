-- Traspasar un proyecto a otra dueña (internal/accounts/traspaso.go, docs/diseno/traspaso-de-proyecto.md).

-- name: LockProjectForTransfer :one
-- Cambia org_id, que está en índices únicos: quien está escribiendo algo del proyecto (FOR KEY SHARE) termina antes.
SELECT * FROM projects WHERE id = $1 FOR UPDATE;

-- name: TransferBlocker :one
-- Lo primero que impide traspasarlo, o ''. Cruza organizaciones: va en mantenimiento.
SELECT (CASE
    WHEN EXISTS (SELECT 1 FROM projects o WHERE o.jigd_project = sqlc.arg(jigd_project)::text AND o.id <> sqlc.arg(project_id)::uuid)
        THEN 'compartido'
    WHEN EXISTS (SELECT 1 FROM projects o WHERE o.org_id = sqlc.arg(destination)::uuid AND jighub_clave(o.slug) = jighub_clave(sqlc.arg(slug)::text))
        OR EXISTS (SELECT 1 FROM project_reservations v WHERE v.org_id = sqlc.arg(destination)::uuid AND jighub_clave(v.slug) = jighub_clave(sqlc.arg(slug)::text) AND v.expires_at > now())
        OR EXISTS (SELECT 1 FROM project_redirects r WHERE r.org_id = sqlc.arg(destination)::uuid AND jighub_clave(r.slug) = jighub_clave(sqlc.arg(slug)::text)
                   AND r.project_id IS DISTINCT FROM sqlc.arg(project_id)::uuid)
        THEN 'nombre'
    WHEN EXISTS (SELECT 1 FROM moderation_actions m WHERE m.project_id = sqlc.arg(project_id)::uuid AND m.undone_at IS NULL)
        OR EXISTS (SELECT 1 FROM account_suspensions s WHERE s.hidden -> 'closed' @> to_jsonb(sqlc.arg(origin)::uuid)
                   OR s.hidden -> 'closed' @> to_jsonb(sqlc.arg(destination)::uuid)
                   OR jsonb_exists(s.hidden -> 'projects', sqlc.arg(project_id)::uuid::text))
        THEN 'moderacion'
    WHEN (sqlc.arg(private)::boolean AND EXISTS (SELECT 1 FROM projects c WHERE c.origin_project_id = sqlc.arg(project_id)::uuid))
        THEN 'derivados'
    WHEN EXISTS (SELECT 1 FROM packages k WHERE k.project_id = sqlc.arg(project_id)::uuid) THEN 'paquetes'
    WHEN EXISTS (SELECT 1 FROM project_import_writes w WHERE w.jigd_project = sqlc.arg(jigd_project)::text)
        OR EXISTS (SELECT 1 FROM migrations g WHERE g.project_id = sqlc.arg(project_id)::uuid AND g.state IN ('queued', 'running', 'waiting'))
        THEN 'importando'
    WHEN EXISTS (SELECT 1 FROM proposals q WHERE q.project_id = sqlc.arg(project_id)::uuid AND q.pending_approval IS NOT NULL) THEN 'propuesta'
    WHEN EXISTS (SELECT 1 FROM task_runs t WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.state IN ('queued', 'running')) THEN 'tareas'
    WHEN EXISTS (SELECT 1 FROM storage_holds h WHERE h.project_id = sqlc.arg(project_id)::uuid AND h.expires_at > now()) THEN 'subida'
    ELSE '' END)::text AS motivo;

-- name: DeleteVetoedProjectRoles :exec
DELETE FROM project_roles r
WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.user_id IS NOT NULL AND jighub_vetada(sqlc.arg(org_id)::uuid, r.user_id);

-- name: TransferProject :exec
SELECT jighub_traspasar_proyecto(sqlc.arg(project_id)::uuid, sqlc.arg(origin)::uuid, sqlc.arg(destination)::uuid, sqlc.arg(actor)::uuid);

-- name: CopyDiscussionLabelFollows :exec
-- Tras traspasar: quien seguía en las discusiones del proyecto una etiqueta de la organización de origen sigue la del
-- proyecto que ocupa su lugar (la de su mismo nombre).
INSERT INTO discussion_follows (project_id, user_id, label_id, created_at)
SELECT f.project_id, f.user_id, nueva.id, f.created_at
FROM discussion_follows f
JOIN labels vieja ON vieja.id = f.label_id AND vieja.project_id IS NULL AND vieja.org_id = sqlc.arg(origin)::uuid
JOIN labels nueva ON nueva.project_id = f.project_id AND lower(nueva.name) = lower(vieja.name)
WHERE f.project_id = sqlc.arg(project_id)::uuid
ON CONFLICT DO NOTHING;

-- name: DropOriginDiscussionLabelFollows :exec
-- Lo que sigue apuntando a una etiqueta del origen ya no puede avisar de nada: la etiqueta no se quedó en el proyecto.
DELETE FROM discussion_follows f USING labels vieja
WHERE f.project_id = sqlc.arg(project_id)::uuid AND vieja.id = f.label_id AND vieja.project_id IS NULL
  AND vieja.org_id = sqlc.arg(origin)::uuid;

-- name: SettleTransfers :exec
SELECT jighub_asentar_traspasos();

-- name: GetProjectRedirect :one
SELECT project_id FROM project_redirects WHERE org_id = sqlc.arg(org_id) AND jighub_clave(slug) = jighub_clave(sqlc.arg(slug)::text);

-- name: ListRedirectSlugs :many
SELECT slug FROM project_redirects WHERE org_id = $1;

-- name: ListTransferKeptAccess :many
-- Quién conserva su acceso: lo dado persona a persona, menos a los agentes de la organización de origen.
SELECT u.handle, r.role FROM project_roles_live r JOIN users u ON u.id = r.user_id
WHERE r.project_id = sqlc.arg(project_id)::uuid AND u.responsible_org_id IS DISTINCT FROM sqlc.arg(origin)::uuid
ORDER BY lower(u.handle);

-- name: ListTransferLostTeams :many
-- Los equipos con acceso y sus subequipos, que lo heredan; de cada uno, su rol más alto.
SELECT DISTINCT ON (t.slug) t.slug, r.role FROM project_roles_live r
JOIN team_lineage l ON l.ancestor_id = r.team_id
JOIN teams t ON t.id = l.team_id
WHERE r.project_id = sqlc.arg(project_id)::uuid
ORDER BY t.slug, array_position(ARRAY['owner', 'maintainer', 'contributor', 'reader'], r.role);

-- name: CountTransferLosses :one
SELECT
    (SELECT count(*) FROM project_roles_live r JOIN users u ON u.id = r.user_id
      WHERE r.project_id = sqlc.arg(project_id)::uuid AND u.responsible_org_id = sqlc.arg(origin)::uuid)::int AS agents,
    (SELECT count(*) FROM webhooks w WHERE w.project_id = sqlc.arg(project_id)::uuid)::int AS webhooks,
    (SELECT count(*) FROM runner_projects rp WHERE rp.project_id = sqlc.arg(project_id)::uuid)::int AS runners,
    (SELECT count(*) FROM trust_policies p WHERE p.project_id = sqlc.arg(project_id)::uuid)::int AS ci_policies,
    (SELECT count(*) FROM project_push_mirrors e WHERE e.project_id = sqlc.arg(project_id)::uuid)::int AS mirrors,
    (SELECT count(*) FROM project_deploy_keys k WHERE k.project_id = sqlc.arg(project_id)::uuid AND octet_length(k.key_sealed) > 0)::int AS deploy_keys,
    ((SELECT count(*) FROM automation_rules a WHERE a.project_id = sqlc.arg(project_id)::uuid)
      + (SELECT count(*) FROM recurring_issues i WHERE i.project_id = sqlc.arg(project_id)::uuid))::int AS automations, -- y los issues que se repiten
    (SELECT count(*) FROM project_sites s WHERE s.project_id = sqlc.arg(project_id)::uuid AND s.blocked_at IS NULL)::int AS sites,
    (SELECT count(*) FROM board_items b WHERE b.project_id = sqlc.arg(project_id)::uuid)::int AS board_cards;

-- name: ListTransferNotified :many
-- A quién se avisa: las personas dueñas de las dos organizaciones.
SELECT DISTINCT u.handle FROM org_members m JOIN users u ON u.id = m.user_id
WHERE m.org_id = ANY(sqlc.arg(orgs)::uuid[]) AND m.role = 'owner' AND u.kind = 'person'
  AND u.disabled_at IS NULL AND u.deleted_at IS NULL
ORDER BY u.handle;
