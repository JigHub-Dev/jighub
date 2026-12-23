-- Renombrar organizaciones, cuentas y proyectos (internal/accounts/renombrar.go, docs/diseno/renombrar.md).

-- name: AddRenamedName :exec
INSERT INTO renamed_names (kind, slug, subject, renamed_by) VALUES ($1, $2, $3, $4);

-- name: CountRecentRenames :one
-- Cuántos cambios de esa cosa van en 30 días y cuándo fue el primero de ellos (para decir cuándo vuelve a caber).
SELECT count(*) AS n, COALESCE(min(created_at), now())::timestamptz AS oldest
FROM renamed_names WHERE kind = @kind AND subject = @subject AND created_at > now() - interval '30 days';

-- name: NameTakenForRename :one
-- ¿Choca el nombre (por su esqueleto) con algo que no sea lo propio? `user_id` es la cuenta que se renombra y `org_id` la
-- organización (o su espacio personal). Cuentas, sus nombres anteriores, organizaciones y reservas.
SELECT (EXISTS (SELECT 1 FROM users u WHERE jighub_esqueleto(u.handle) = @skeleton::text AND u.id IS DISTINCT FROM sqlc.narg(user_id)::uuid)
    OR EXISTS (SELECT 1 FROM organizations o WHERE jighub_esqueleto(o.slug) = @skeleton::text AND o.id IS DISTINCT FROM sqlc.narg(org_id)::uuid)
    OR EXISTS (SELECT 1 FROM user_handles h WHERE jighub_esqueleto(h.handle) = @skeleton::text AND h.user_id IS DISTINCT FROM sqlc.narg(user_id)::uuid)
    OR EXISTS (SELECT 1 FROM renamed_names r WHERE r.kind <> 'project' AND jighub_esqueleto(r.slug) = @skeleton::text
               AND r.subject IS DISTINCT FROM sqlc.narg(user_id)::uuid AND r.subject IS DISTINCT FROM sqlc.narg(org_id)::uuid))::boolean;

-- name: GetOrgByFormerSlug :one
-- La organización que respondía en esa dirección: la renombrada, o el espacio personal de la cuenta renombrada.
SELECT o.* FROM renamed_names r
JOIN organizations o ON (r.kind = 'org' AND o.id = r.subject)
    OR (r.kind = 'user' AND o.slug = (SELECT u.handle FROM users u WHERE u.id = r.subject)
        AND EXISTS (SELECT 1 FROM org_origins g WHERE g.organization_id = o.id AND g.personal AND g.created_by = r.subject))
WHERE r.slug = @slug AND r.kind <> 'project'
ORDER BY r.id DESC LIMIT 1;

-- name: GetUserByFormerHandle :one
SELECT u.* FROM renamed_names r JOIN users u ON u.id = r.subject
WHERE r.kind = 'user' AND r.slug = @handle
ORDER BY r.id DESC LIMIT 1;

-- name: RenameOrgSlug :one
-- El nombre visible solo cambia si era el corto.
UPDATE organizations SET slug = @new_slug::text, name = CASE WHEN name = slug THEN @new_slug::text ELSE name END
WHERE id = @id RETURNING *;

-- name: RenameUserHandle :one
UPDATE users SET handle = @new_handle::text, display_name = CASE WHEN display_name = handle THEN @new_handle::text ELSE display_name END,
    updated_at = now()
WHERE id = @id RETURNING *;

-- name: RenameProjectSlug :one
UPDATE projects SET slug = @new_slug::text, name = CASE WHEN name = slug THEN @new_slug::text ELSE name END
WHERE id = @id AND org_id = @org_id RETURNING *;

-- name: AddRenameRedirect :exec
-- La misma reserva que la del traspaso, ya asentada: no hay filas que mover.
INSERT INTO project_redirects (org_id, slug, project_id, transferred_by, settled_at) VALUES (@org_id, @slug, @project_id, @actor, now())
ON CONFLICT (org_id, slug) DO UPDATE SET project_id = EXCLUDED.project_id, transferred_by = EXCLUDED.transferred_by,
    created_at = now(), settled_at = now();

-- name: DropRenameRedirect :exec
-- El proyecto vuelve a una dirección que fue suya.
DELETE FROM project_redirects WHERE org_id = @org_id AND jighub_clave(slug) = jighub_clave(@slug::text) AND project_id = @project_id;

-- name: ProjectRenameBlocker :one
-- Lo primero que impide cambiarle la dirección, o ''. Lo mira dentro de la organización del proyecto y en la lista de
-- suspensiones de la instalación.
SELECT (CASE
    WHEN EXISTS (SELECT 1 FROM projects o WHERE o.org_id = @org_id AND jighub_clave(o.slug) = jighub_clave(@new_slug::text) AND o.id <> @project_id::uuid)
        OR EXISTS (SELECT 1 FROM project_reservations v WHERE v.org_id = @org_id AND jighub_clave(v.slug) = jighub_clave(@new_slug::text) AND v.expires_at > now())
        OR EXISTS (SELECT 1 FROM project_redirects r WHERE r.org_id = @org_id AND jighub_clave(r.slug) = jighub_clave(@new_slug::text)
                   AND r.project_id IS DISTINCT FROM @project_id::uuid)
        THEN 'nombre'
    WHEN EXISTS (SELECT 1 FROM moderation_actions m WHERE m.project_id = @project_id::uuid AND m.undone_at IS NULL)
        OR EXISTS (SELECT 1 FROM account_suspensions s WHERE s.hidden -> 'closed' @> to_jsonb(@org_id::uuid)
                   OR jsonb_exists(s.hidden -> 'projects', sqlc.arg(project_id)::uuid::text))
        THEN 'moderacion'
    WHEN EXISTS (SELECT 1 FROM packages k WHERE k.project_id = @project_id::uuid AND k.format = 'generic') THEN 'paquetes'
    WHEN EXISTS (SELECT 1 FROM migrations g WHERE g.project_id = @project_id::uuid AND g.state IN ('queued', 'running', 'waiting'))
        THEN 'importando'
    ELSE '' END)::text AS motivo;

-- name: OrgRenameBlocker :one
-- Lo primero que impide cambiar el nombre corto de una organización o de un espacio personal, o ''.
SELECT (CASE
    WHEN EXISTS (SELECT 1 FROM account_suspensions s WHERE s.hidden -> 'closed' @> to_jsonb(@org_id::uuid)) THEN 'moderacion'
    WHEN EXISTS (SELECT 1 FROM moderation_actions m JOIN projects p ON p.id = m.project_id WHERE p.org_id = @org_id::uuid AND m.undone_at IS NULL)
        THEN 'moderacion'
    WHEN EXISTS (SELECT 1 FROM packages k WHERE k.org_id = @org_id::uuid) THEN 'paquetes'
    WHEN EXISTS (SELECT 1 FROM migrations g WHERE g.org_id = @org_id::uuid AND g.state IN ('queued', 'running', 'waiting'))
        THEN 'importando'
    ELSE '' END)::text AS motivo;

-- name: ListOrgSiteProjects :many
SELECT s.project_id, p.slug, s.label FROM project_sites s JOIN projects p ON p.id = s.project_id
WHERE p.org_id = @org_id ORDER BY p.slug;

-- name: SetSiteLabel :exec
UPDATE project_sites SET label = @label, updated_at = now() WHERE project_id = @project_id;

-- name: CountOrgRenameEffects :one
-- Lo que el cambio de nombre deja apuntando al de antes, para avisar en la pantalla.
SELECT
    (SELECT count(*) FROM project_sites s JOIN projects p ON p.id = s.project_id WHERE p.org_id = @org_id::uuid)::int AS sites,
    (SELECT count(*) FROM webhooks w WHERE w.org_id = @org_id::uuid)::int AS webhooks,
    (SELECT count(*) FROM trust_policies t WHERE t.org_id = @org_id::uuid)::int AS ci_policies,
    (SELECT count(*) FROM scim_tokens k WHERE k.org_id = @org_id::uuid)::int AS scim_tokens;

-- name: CountProjectRenameEffects :one
SELECT
    (SELECT count(*) FROM project_sites s WHERE s.project_id = @project_id::uuid)::int AS sites,
    (SELECT count(*) FROM webhooks w WHERE w.project_id = @project_id::uuid)::int AS webhooks,
    (SELECT count(*) FROM trust_policies t WHERE t.project_id = @project_id::uuid)::int AS ci_policies,
    (SELECT count(*) FROM packages k WHERE k.project_id = @project_id::uuid AND k.format = 'npm')::int AS npm_packages;

-- name: RenameSignatures :exec
-- El nombre copiado junto a lo que consta que hizo esta cuenta, por su identificador (como BajaFirmas, sin quitar nada). Lo
-- que solo guarda el nombre (historial de checks, retirada de un paquete) se queda con el de entonces. Lo que solo guarda el
-- nombre y decide algo (quién borró un comentario, de quién es un aviso) pasa al nuevo por el viejo, que es de esta cuenta.
WITH cc AS (UPDATE conv_comments SET
                author_name = CASE WHEN author_id = @user_id::uuid THEN @new_handle::text ELSE author_name END,
                deleted_by = CASE WHEN deleted_by = @old_handle::text THEN @new_handle::text ELSE deleted_by END
            WHERE author_id = @user_id::uuid OR deleted_by = @old_handle::text),
     pa AS (UPDATE proposal_assignees a SET name = @new_handle::text WHERE a.user_id = @user_id::uuid
              AND NOT EXISTS (SELECT 1 FROM proposal_assignees o WHERE o.project_id = a.project_id AND o.number = a.number AND o.name = @new_handle::text)),
     ia AS (UPDATE issue_assignees a SET name = @new_handle::text WHERE a.user_id = @user_id::uuid
              AND NOT EXISTS (SELECT 1 FROM issue_assignees o WHERE o.issue_id = a.issue_id AND o.name = @new_handle::text)),
     nt AS (UPDATE conv_notices SET
                from_name = CASE WHEN from_name = @old_handle::text THEN @new_handle::text ELSE from_name END,
                recipient_agent = CASE WHEN recipient_agent = @old_handle::text THEN @new_handle::text ELSE recipient_agent END
            WHERE from_name = @old_handle::text OR recipient_agent = @old_handle::text),
     wk AS (UPDATE wiki_revisions SET author_name = @new_handle::text WHERE author_id = @user_id::uuid),
     wi AS (UPDATE wiki_images SET uploaded_by_name = @new_handle::text WHERE uploaded_by = @user_id::uuid),
     wsg AS (UPDATE wiki_suggestions SET
                author_name = CASE WHEN author_id = @user_id::uuid THEN @new_handle::text ELSE author_name END,
                decided_name = CASE WHEN decided_by = @user_id::uuid THEN @new_handle::text ELSE decided_name END
            WHERE author_id = @user_id::uuid OR decided_by = @user_id::uuid),
     snc AS (UPDATE snippet_comments SET author_name = @new_handle::text WHERE author_id = @user_id::uuid),
     cm AS (UPDATE conv_moderation SET by_name = @new_handle::text WHERE by_id = @user_id::uuid),
     cr AS (UPDATE conv_revisions SET
                by_name = CASE WHEN by_id = @user_id::uuid THEN @new_handle::text ELSE by_name END,
                purged_by = CASE WHEN purged_by_id = @user_id::uuid THEN @new_handle::text ELSE purged_by END
            WHERE by_id = @user_id::uuid OR purged_by_id = @user_id::uuid),
     pr AS (UPDATE purge_requests SET
                requested_by_name = CASE WHEN requested_by = @user_id::uuid THEN @new_handle::text ELSE requested_by_name END,
                confirmed_by_name = CASE WHEN confirmed_by = @user_id::uuid THEN @new_handle::text ELSE confirmed_by_name END,
                cancelled_by_name = CASE WHEN cancelled_by = @user_id::uuid THEN @new_handle::text ELSE cancelled_by_name END
            WHERE requested_by = @user_id::uuid OR confirmed_by = @user_id::uuid OR cancelled_by = @user_id::uuid),
     lr AS (UPDATE land_reviews SET
                reviewer_name = CASE WHEN reviewer_id = @user_id::uuid THEN @new_handle::text ELSE reviewer_name END,
                body_purged_by = CASE WHEN body_purged_by_id = @user_id::uuid THEN @new_handle::text ELSE body_purged_by END,
                resolution_purged_by = CASE WHEN resolution_purged_by_id = @user_id::uuid THEN @new_handle::text ELSE resolution_purged_by END
            WHERE reviewer_id = @user_id::uuid OR body_purged_by_id = @user_id::uuid OR resolution_purged_by_id = @user_id::uuid),
     dis AS (UPDATE discussions SET author_name = @new_handle::text WHERE author_id = @user_id::uuid),
     iss AS (UPDATE issues SET author_name = @new_handle::text WHERE author_id = @user_id::uuid),
     pro AS (UPDATE proposals SET
                author_name = CASE WHEN author_id = @user_id::uuid THEN @new_handle::text ELSE author_name END,
                merged_by_name = CASE WHEN merged_by_id = @user_id::uuid THEN @new_handle::text ELSE merged_by_name END,
                pending_by_name = CASE WHEN pending_by_id = @user_id::uuid THEN @new_handle::text ELSE pending_by_name END
            WHERE author_id = @user_id::uuid OR merged_by_id = @user_id::uuid OR pending_by_id = @user_id::uuid),
     rr AS (UPDATE review_requests SET
                requested_name = CASE WHEN requested_user_id = @user_id::uuid THEN @new_handle::text ELSE requested_name END,
                requested_by_name = CASE WHEN requested_by_id = @user_id::uuid THEN @new_handle::text ELSE requested_by_name END
            WHERE requested_user_id = @user_id::uuid OR requested_by_id = @user_id::uuid),
     chk AS (UPDATE change_checks SET reported_by_name = @new_handle::text WHERE reported_by_id = @user_id::uuid),
     bo AS (UPDATE boards SET created_by_name = @new_handle::text WHERE created_by = @user_id::uuid),
     rel AS (UPDATE releases SET created_by = @new_handle::text WHERE created_by_id = @user_id::uuid),
     pkg AS (UPDATE package_versions SET published_by = @new_handle::text WHERE published_by_id = @user_id::uuid),
     tr AS (UPDATE task_runs SET actor_name = @new_handle::text WHERE actor_id = @user_id::uuid),
     dep AS (UPDATE deployments SET
                requested_by = CASE WHEN requested_by_id = @user_id::uuid THEN @new_handle::text ELSE requested_by END,
                decided_by = CASE WHEN decided_by_id = @user_id::uuid THEN @new_handle::text ELSE decided_by END
            WHERE requested_by_id = @user_id::uuid OR decided_by_id = @user_id::uuid),
     dev AS (UPDATE deployment_events SET actor = @new_handle::text WHERE actor_id = @user_id::uuid)
SELECT 1;

-- name: UsersByFormerHandles :many
-- Las cuentas que se llamaban así: written es el nombre escrito. El nombre queda reservado, así que solo puede ser de una.
SELECT r.slug AS written, sqlc.embed(u) FROM renamed_names r JOIN users u ON u.id = r.subject
WHERE r.kind = 'user' AND r.slug = ANY(@handles::text[]);

-- name: ListFormerHandles :many
SELECT DISTINCT slug FROM renamed_names WHERE kind = 'user' AND subject = ANY(@subjects::uuid[]);

-- name: ListFormerOrgSlugs :many
-- Los nombres de antes de la organización; si es un espacio personal, también los de su cuenta.
SELECT DISTINCT r.slug FROM renamed_names r
JOIN organizations o ON o.id = @org_id
WHERE (r.kind = 'org' AND r.subject = o.id)
   OR (r.kind = 'user' AND o.slug = (SELECT u.handle FROM users u WHERE u.id = r.subject)
       AND EXISTS (SELECT 1 FROM org_origins g WHERE g.organization_id = o.id AND g.personal AND g.created_by = r.subject));

-- name: ListFormerProjectSlugs :many
SELECT slug FROM project_redirects WHERE org_id = @org_id AND project_id = @project_id::uuid;
