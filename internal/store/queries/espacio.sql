-- Tope de espacio por dueño (internal/espacio). Casi todas cruzan organizaciones de un mismo dueño: van en mantenimiento.

-- name: LockStorageOwner :exec
-- Un reparto a la vez por dueño, hasta el fin de la transacción: dos subidas no se quedan las dos con el mismo hueco.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:espacio:' || current_schema() || ':' || sqlc.arg(owner_key)::text, 0));

-- name: GetOrgCreator :one
SELECT created_by FROM org_origins WHERE organization_id = $1;

-- name: ListOrgsSharingStorage :many
-- Las organizaciones que gastan el espacio de una persona: las que creó, en un plan base y sin un límite de espacio a mano.
SELECT o.organization_id FROM org_origins o
LEFT JOIN org_subscriptions s ON s.org_id = o.organization_id
WHERE o.created_by = $1
  AND COALESCE(s.plan_key, sqlc.arg(default_plan)::text) = ANY (sqlc.arg(base_plans)::text[])
  AND NOT EXISTS (SELECT 1 FROM org_quota_overrides q WHERE q.org_id = o.organization_id AND q.resource = 'storage_mb')
ORDER BY o.organization_id;

-- name: ListOrgsWithStorage :many
-- Las organizaciones que pueden tener un tope que repartir: las que tienen proyectos.
SELECT DISTINCT org_id FROM projects ORDER BY org_id;

-- name: ListOrgsToSweep :many
-- Las organizaciones con algo que repartir en esta vuelta: un proyecto sin medir, cuyo tronco avanzó o cuyo texto cambió desde
-- que se midió; el dueño en su tope o con un aviso abierto (liberar sitio no deja otra huella); un apartado recién vencido; el
-- plan o un límite cambiados; y la tanda del minuto (`slot` de 1440), que repasa todas una vez al día. Lo que jighub guarda en
-- su disco reparte al escribirse.
SELECT DISTINCT p.org_id FROM projects p
LEFT JOIN project_storage s ON s.project_id = p.id
LEFT JOIN trunk_index_state t ON t.project_id = p.id
LEFT JOIN project_text x ON x.project_id = p.id
LEFT JOIN org_origins oo ON oo.organization_id = p.org_id
WHERE (p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL
       AND (s.project_id IS NULL OR t.refreshed_at > s.measured_at OR COALESCE(x.bytes, 0) <> s.text_bytes OR s.owner_full))
   OR EXISTS (SELECT 1 FROM storage_alerts a WHERE a.level > 0
              AND (a.owner_kind = 'org' AND a.owner_id = p.org_id OR a.owner_kind = 'persona' AND a.owner_id = oo.created_by))
   OR EXISTS (SELECT 1 FROM storage_holds h WHERE h.org_id = p.org_id AND h.expires_at <= now() AND h.expires_at > now() - interval '5 minutes')
   OR EXISTS (SELECT 1 FROM org_subscriptions b WHERE b.org_id = p.org_id AND b.updated_at > s.measured_at)
   OR EXISTS (SELECT 1 FROM org_quota_overrides q WHERE q.org_id = p.org_id AND q.updated_at > s.measured_at)
   OR EXISTS (SELECT 1 FROM storage_grants g WHERE g.user_id = oo.created_by AND g.updated_at > s.measured_at)
   -- Una ejecución que acabó dejó registro y salida, que no apartan sitio antes: se reparte en la vuelta siguiente.
   OR EXISTS (SELECT 1 FROM task_runs r WHERE r.project_id = p.id AND r.created_at > s.measured_at - interval '3 days'
              AND r.finished_at > s.measured_at)
   OR ('x' || right(p.org_id::text, 4))::bit(16)::int % 1440 = sqlc.arg(slot)::int
ORDER BY p.org_id;

-- name: ListStorageProjects :many
-- Sin las filas en duda ni las desligadas: lo que hoy hay en jig con ese nombre no es, o no se sabe si es, de este dueño.
SELECT p.id, p.org_id, o.slug AS org_slug, p.slug, p.name, p.jigd_project,
       COALESCE(s.bytes, 0)::bigint AS bytes, COALESCE(s.quota_bytes, 0)::bigint AS quota_bytes,
       COALESCE(s.tip, 0)::bigint AS tip, s.changed_at, (s.project_id IS NOT NULL)::boolean AS measured,
       -- Lo apartado para sus `land` en marcha.
       -- Se pidió borrarlo y jig no lo confirmó: si ya no está en jig, su copia ocupa hasta que caduque.
       EXISTS (SELECT 1 FROM deleted_backups d WHERE d.project_id = p.id AND d.bytes IS NULL
               AND d.requested_at > now() - interval '7 days')::boolean AS deleting
FROM projects p
JOIN organizations o ON o.id = p.org_id
LEFT JOIN project_storage s ON s.project_id = p.id
WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[]) AND p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL
ORDER BY p.id;

-- name: SaveProjectStorage :exec
INSERT INTO project_storage (project_id, bytes, quota_bytes, tip, changed_at, measured_at, text_bytes)
VALUES (sqlc.arg(project_id), sqlc.arg(bytes), sqlc.arg(quota_bytes), sqlc.arg(tip), sqlc.narg(changed_at), now(),
        COALESCE((SELECT x.bytes FROM project_text x WHERE x.project_id = sqlc.arg(project_id)), 0))
ON CONFLICT (project_id) DO UPDATE SET bytes = EXCLUDED.bytes, quota_bytes = EXCLUDED.quota_bytes, tip = EXCLUDED.tip,
    changed_at = EXCLUDED.changed_at, measured_at = now(), text_bytes = EXCLUDED.text_bytes;

-- name: NoteProjectQuota :exec
-- Un tope que un reparto puso en jig y no llegó a anotar con lo demás (internal/espacio/instalacion.go). Solo sube.
INSERT INTO project_storage (project_id, bytes, quota_bytes, measured_at)
VALUES (sqlc.arg(project_id), sqlc.arg(bytes), sqlc.arg(quota_bytes), now())
ON CONFLICT (project_id) DO UPDATE SET quota_bytes = GREATEST(project_storage.quota_bytes, EXCLUDED.quota_bytes);

-- name: SumStoredFileBytes :one
-- Todo archivo que jighub guarda en su disco a cuenta de un dueño se suma aquí: adjuntos y descargables de versiones, contenido
-- de propuestas (lo paga quien lo sube; person_id, si el dueño es una persona), portadas, imágenes de wikis, logos de aplicaciones, clones de espejos
-- y los estados de CI con su historial (ya contados en cada check), y los archivos que dejan las tareas en runners.
-- proposals es todo lo guardado; merged, de ello, los archivos de la versión que entró en cada propuesta unida (aunque sean copia
-- de una anterior, que paga la misma cuenta). Cuánto de merged no cuenta lo decide internal/espacio, con el máximo por dueño.
WITH paid AS (
    SELECT v.id FROM proposal_revisions v WHERE v.charged_user = sqlc.narg(person_id)::uuid
    UNION SELECT v.id FROM proposal_revisions v WHERE v.charged_org = ANY (sqlc.arg(org_ids)::uuid[])
    UNION SELECT v.id FROM proposals pr JOIN proposal_revisions v ON v.proposal_id = pr.id
          WHERE v.charged_user IS NULL AND v.charged_org IS NULL
            AND (pr.author_id = sqlc.narg(person_id)::uuid AND pr.responsible_id IS NULL OR pr.responsible_id = sqlc.narg(person_id)::uuid)
)
SELECT
    (COALESCE((SELECT sum(a.size) FROM release_attachments a JOIN releases r ON r.id = a.release_id JOIN projects p ON p.id = r.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   + COALESCE((SELECT sum(g.size) FROM release_assets g JOIN releases r ON r.id = g.release_id JOIN projects p ON p.id = r.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[]) AND g.state = 'ready'), 0)
   + COALESCE((SELECT sum(x.size) FROM package_files x JOIN package_versions v ON v.id = x.version_id JOIN packages k ON k.id = v.package_id
               JOIN projects p ON p.id = k.project_id WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   -- Las capas de contenedores, una vez por repositorio (el UNION quita las repetidas).
   + COALESCE((SELECT sum(z.size) FROM (
                   SELECT p.org_id, b.name, b.digest, b.size FROM package_blobs b JOIN projects p ON p.id = b.project_id
                   WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])
                   UNION SELECT w.org_id, w.name, w.digest, w.size FROM package_pending_blobs w
                   WHERE w.org_id = ANY (sqlc.arg(org_ids)::uuid[])) z), 0)
   -- Adjuntos que quitaron los agentes: siguen en el disco mientras estén en la papelera.
   + COALESCE((SELECT sum((t.data->>'bytes')::bigint) FROM trash_entries t JOIN projects p ON p.id = t.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[]) AND t.kind IN ('release_attachment', 'release_draft')), 0))::bigint AS releases,
    COALESCE((SELECT sum(octet_length(n.note) + COALESCE((SELECT sum(octet_length(c.path) + COALESCE(octet_length(c.old_path), 0) + COALESCE(octet_length(c.new_content), 0) + octet_length(c.diff))
                                                         FROM proposal_changes c WHERE c.revision_id = n.id AND NOT c.reused), 0))
              FROM proposal_revisions n WHERE n.id IN (SELECT paid.id FROM paid)), 0)::bigint AS proposals,
    COALESCE((SELECT sum(octet_length(e.new_content))
              FROM proposal_revisions m
              JOIN proposals u ON u.id = m.proposal_id AND u.rev = m.rev AND u.state = 'merged'
              JOIN proposal_changes e ON e.revision_id = m.id
              WHERE m.id IN (SELECT paid.id FROM paid)), 0)::bigint AS merged,
    -- Portadas e imágenes de las wikis.
    (COALESCE((SELECT sum(octet_length(c.data)) FROM project_covers c JOIN projects p ON p.id = c.project_id
              WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   + COALESCE((SELECT sum(octet_length(w.data)) FROM wiki_images w JOIN projects p ON p.id = w.project_id
              WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0))::bigint AS covers,
    (COALESCE((SELECT sum(octet_length(o.logo)) FROM oauth_apps o
              WHERE o.owner_org_id = ANY (sqlc.arg(org_ids)::uuid[]) OR o.owner_user_id = sqlc.narg(person_id)::uuid), 0)
   + COALESCE((SELECT sum(octet_length(x.data)) FROM app_screenshots x JOIN oauth_apps o ON o.id = x.app_id
              WHERE o.owner_org_id = ANY (sqlc.arg(org_ids)::uuid[]) OR o.owner_user_id = sqlc.narg(person_id)::uuid), 0))::bigint AS logos,
    (COALESCE((SELECT sum(octet_length(f.large) + octet_length(f.small)) FROM avatars f JOIN users w ON w.id = f.user_id
              WHERE w.id = sqlc.narg(person_id)::uuid OR w.responsible_user_id = sqlc.narg(person_id)::uuid
                 OR w.responsible_org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)::bigint
  -- Y las imágenes del diseño propio de un perfil, que solo tienen las personas, y del de la página de una organización.
  + COALESCE((SELECT sum(octet_length(d.data)) FROM profile_design_images d WHERE d.user_id = sqlc.narg(person_id)::uuid), 0)
  + COALESCE((SELECT sum(octet_length(d.data)) FROM org_design_images d WHERE d.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
  + COALESCE((SELECT sum(octet_length(i.large) + octet_length(i.small)) FROM org_images i WHERE i.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0))::bigint AS photos,
    -- Estados de CI e informes de análisis (los de un @N y los de versiones de propuesta).
    (COALESCE((SELECT sum(k.bytes) FROM change_checks k JOIN projects p ON p.id = k.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   + COALESCE((SELECT sum(a.bytes) FROM analysis_report a JOIN projects p ON p.id = a.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   + COALESCE((SELECT sum(a.bytes) FROM analysis_proposal_report a JOIN projects p ON p.id = a.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   + COALESCE((SELECT sum(a.bytes) FROM test_report a JOIN projects p ON p.id = a.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0))::bigint AS checks,
    -- Conversación, issues y notas de incidente (project_text ya va sumado por proyecto) y las notas de versión.
    (COALESCE((SELECT sum(t.bytes) FROM project_text t JOIN projects p ON p.id = t.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   + COALESCE((SELECT sum(octet_length(r.notes_md)) FROM releases r JOIN projects p ON p.id = r.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   + COALESCE((SELECT sum(octet_length(k.readme) + COALESCE((SELECT sum(octet_length(v.manifest::text)) FROM package_versions v WHERE v.package_id = k.id), 0))
               FROM packages k JOIN projects p ON p.id = k.project_id WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   -- Lo dejado en pedidos, con las versiones que se guardan.
   + COALESCE((SELECT sum(octet_length(v.data)) FROM request_file_versions v JOIN projects p ON p.id = v.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0))::bigint AS texts,
    -- Las tareas en runners: archivos, registro y salida.
    (COALESCE((SELECT sum(f.size) FROM task_run_files f JOIN task_runs r ON r.id = f.run_id JOIN projects p ON p.id = r.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   + COALESCE((SELECT sum(octet_length(l.data)) FROM task_run_log l JOIN task_runs r ON r.id = l.run_id JOIN projects p ON p.id = r.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)
   + COALESCE((SELECT sum(octet_length(r.output)) FROM task_runs r JOIN projects p ON p.id = r.project_id
               WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0))::bigint AS task_files,
    -- Las imágenes pegadas en issues las paga quien las sube (o quien responde por el agente), sea de quien sea el proyecto.
    COALESCE((SELECT sum(octet_length(i.data)) FROM issue_images i JOIN users w ON w.id = i.uploader_id
              WHERE w.id = sqlc.narg(person_id)::uuid OR w.responsible_user_id = sqlc.narg(person_id)::uuid
                 OR w.responsible_org_id = ANY (sqlc.arg(org_ids)::uuid[])), 0)::bigint AS issue_images;

-- name: SumInstallationStorage :one
-- Todo el contenido de la instalación, para su tope (internal/espacio/instalacion.go). Lo que sume SumStoredFileBytes tiene que
-- sumarse también aquí (aquí sin separar por dueño, y con lo unido entero: ocupa disco igual). files es lo que no es de jig (con
-- lo apartado y las copias de proyectos borrados); project_bytes lo de todos los proyectos en jig y mine_bytes la parte de
-- org_ids; other_headroom, lo que los topes puestos en jig dejan crecer a los proyectos que no son de org_ids; orgs y
-- active_orgs, cuántas organizaciones tienen proyectos y cuántas cambiaron desde active_since.
WITH held AS (
    -- Una fila en duda o desligada no se vuelve a repartir y su tope era el de un proyecto de jig que ya no está con ese nombre (y
    -- jighub no da tokens para él): sin hueco, o contaría para siempre.
    SELECT s.bytes, s.changed_at, p.org_id,
           CASE WHEN p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL THEN GREATEST(s.quota_bytes - s.bytes, 0) ELSE 0 END AS headroom,
           -- COALESCE: sin organizaciones el arreglo puede llegar nulo, y entonces nada es «mío».
           COALESCE(p.org_id = ANY (sqlc.arg(org_ids)::uuid[]) AND p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL, false) AS mine
    FROM project_storage s JOIN projects p ON p.id = s.project_id
)
SELECT
    (COALESCE((SELECT sum(a.size) FROM release_attachments a), 0)
   + COALESCE((SELECT sum(g.size) FROM release_assets g WHERE g.state = 'ready'), 0)
   + COALESCE((SELECT sum(x.size) FROM package_files x), 0)
   + COALESCE((SELECT sum(z.size) FROM (
                   SELECT p.org_id, b.name, b.digest, b.size FROM package_blobs b JOIN projects p ON p.id = b.project_id
                   UNION SELECT w.org_id, w.name, w.digest, w.size FROM package_pending_blobs w) z), 0)
   + COALESCE((SELECT sum((t.data->>'bytes')::bigint) FROM trash_entries t WHERE t.kind IN ('release_attachment', 'release_draft')), 0)
   + COALESCE((SELECT sum(octet_length(k.readme)) FROM packages k), 0)
   + COALESCE((SELECT sum(octet_length(v.manifest::text)) FROM package_versions v), 0)
   + COALESCE((SELECT sum(octet_length(n.note)) FROM proposal_revisions n), 0)
   + COALESCE((SELECT sum(octet_length(c.path) + COALESCE(octet_length(c.old_path), 0) + COALESCE(octet_length(c.new_content), 0) + octet_length(c.diff))
               FROM proposal_changes c WHERE NOT c.reused), 0)
   + COALESCE((SELECT sum(octet_length(v.data)) FROM project_covers v), 0)
   + COALESCE((SELECT sum(octet_length(i.data)) FROM wiki_images i), 0)
   + COALESCE((SELECT sum(octet_length(i.data)) FROM issue_images i), 0)
   + COALESCE((SELECT sum(octet_length(v.data)) FROM request_file_versions v), 0)
   + COALESCE((SELECT sum(octet_length(o.logo)) FROM oauth_apps o), 0)
   + COALESCE((SELECT sum(octet_length(x.data)) FROM app_screenshots x), 0)
   + COALESCE((SELECT sum(octet_length(f.large) + octet_length(f.small)) FROM avatars f), 0)
   + COALESCE((SELECT sum(octet_length(d.data)) FROM profile_design_images d), 0)
   + COALESCE((SELECT sum(octet_length(d.data)) FROM org_design_images d), 0)
   + COALESCE((SELECT sum(octet_length(i.large) + octet_length(i.small)) FROM org_images i), 0)
   + COALESCE((SELECT sum(k.bytes) FROM change_checks k), 0)
   + COALESCE((SELECT sum(a.bytes) FROM analysis_report a), 0)
   + COALESCE((SELECT sum(a.bytes) FROM analysis_proposal_report a), 0)
   + COALESCE((SELECT sum(a.bytes) FROM test_report a), 0)
   + COALESCE((SELECT sum(x.bytes) FROM project_text x), 0)
   + COALESCE((SELECT sum(octet_length(r.notes_md)) FROM releases r), 0)
   + COALESCE((SELECT sum(t.bytes) FROM storage_holds t WHERE t.expires_at > now()), 0)
   + COALESCE((SELECT sum(f.size) FROM task_run_files f), 0)
   + COALESCE((SELECT sum(octet_length(l.data)) FROM task_run_log l), 0)
   + COALESCE((SELECT sum(octet_length(r.output)) FROM task_runs r), 0)
   + COALESCE((SELECT sum(b.bytes) FROM deleted_backups b WHERE b.expires_ms > sqlc.arg(now_ms)::bigint), 0))::bigint AS files,
    COALESCE((SELECT sum(held.bytes) FROM held), 0)::bigint AS project_bytes,
    COALESCE((SELECT sum(held.bytes) FROM held WHERE held.mine), 0)::bigint AS mine_bytes,
    COALESCE((SELECT sum(held.headroom) FROM held WHERE NOT held.mine), 0)::bigint AS other_headroom,
    (SELECT count(DISTINCT p.org_id) FROM projects p)::bigint AS orgs,
    (SELECT count(DISTINCT held.org_id) FROM held WHERE held.changed_at > sqlc.arg(active_since)::timestamptz)::bigint AS active_orgs;

-- name: ListInstanceAdminIDs :many
-- A quién avisar de que la instalación se llena.
SELECT id FROM users WHERE is_instance_admin AND disabled_at IS NULL ORDER BY handle LIMIT 3;

-- name: ListReleaseStorage :many
-- Lo que ocupa cada versión: sus adjuntos y sus descargables.
SELECT r.id, r.tag, r.project_id, count(*)::int AS files, sum(f.size)::bigint AS bytes
FROM (
    SELECT release_id, size FROM release_attachments
    UNION ALL
    SELECT release_id, size FROM release_assets WHERE state = 'ready'
) f
JOIN releases r ON r.id = f.release_id JOIN projects p ON p.id = r.project_id
WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])
GROUP BY r.id
ORDER BY sum(f.size) DESC, r.tag;

-- name: ListPackageStorage :many
-- Lo que ocupa cada paquete: los archivos de sus versiones vigentes (README y metadatos van en los textos).
SELECT k.id, k.format, k.name, k.project_id, count(*)::int AS files, sum(x.size)::bigint AS bytes
FROM (
    SELECT v.package_id, f.size FROM package_files f JOIN package_versions v ON v.id = f.version_id
    UNION ALL
    SELECT o.id AS package_id, b.size FROM package_blobs b
    JOIN packages o ON o.project_id = b.project_id AND o.name = b.name AND o.format = 'oci'
) x
JOIN packages k ON k.id = x.package_id JOIN projects p ON p.id = k.project_id
WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])
GROUP BY k.id
ORDER BY sum(x.size) DESC, k.name;

-- name: ListRunStorage :many
-- Lo que ocupan las ejecuciones de tareas de cada proyecto: archivos, registro y salida. Lo mismo que suma SumStoredFileBytes en
-- task_files, repartido por proyecto.
SELECT r.project_id, count(*)::int AS runs,
       sum(octet_length(r.output) + COALESCE(f.bytes, 0) + COALESCE(l.bytes, 0))::bigint AS bytes
FROM task_runs r
JOIN projects p ON p.id = r.project_id
LEFT JOIN LATERAL (SELECT sum(x.size) AS bytes FROM task_run_files x WHERE x.run_id = r.id) f ON true
LEFT JOIN LATERAL (SELECT sum(octet_length(y.data)) AS bytes FROM task_run_log y WHERE y.run_id = r.id) l ON true
WHERE p.org_id = ANY (sqlc.arg(org_ids)::uuid[])
GROUP BY r.project_id
ORDER BY 3 DESC, r.project_id;

-- name: SumProjectStorage :one
-- Lo que jighub puede atribuir a un proyecto (internal/espacio/desglose.go); measured es la última medida de su código en jig.
-- Lo que sume SumStoredFileBytes por proyecto tiene que salir también aquí.
SELECT
    COALESCE((SELECT s.bytes FROM project_storage s WHERE s.project_id = sqlc.arg(project_id)), 0)::bigint AS measured,
    (COALESCE((SELECT sum(a.size) FROM release_attachments a JOIN releases r ON r.id = a.release_id WHERE r.project_id = sqlc.arg(project_id)), 0)
   + COALESCE((SELECT sum(g.size) FROM release_assets g JOIN releases r ON r.id = g.release_id
               WHERE r.project_id = sqlc.arg(project_id) AND g.state = 'ready'), 0)
   + COALESCE((SELECT sum(octet_length(r.notes_md)) FROM releases r WHERE r.project_id = sqlc.arg(project_id)), 0)
   + COALESCE((SELECT sum((t.data->>'bytes')::bigint) FROM trash_entries t
               WHERE t.project_id = sqlc.arg(project_id) AND t.kind IN ('release_attachment', 'release_draft')), 0))::bigint AS releases,
    (COALESCE((SELECT sum(x.size) FROM package_files x JOIN package_versions v ON v.id = x.version_id JOIN packages k ON k.id = v.package_id
               WHERE k.project_id = sqlc.arg(project_id)), 0)
   + COALESCE((SELECT sum(b.size) FROM package_blobs b WHERE b.project_id = sqlc.arg(project_id)), 0)
   + COALESCE((SELECT sum(octet_length(k.readme) + COALESCE((SELECT sum(octet_length(v.manifest::text)) FROM package_versions v WHERE v.package_id = k.id), 0))
               FROM packages k WHERE k.project_id = sqlc.arg(project_id)), 0))::bigint AS packages,
    COALESCE((SELECT sum(f.size) FROM task_run_files f JOIN task_runs t ON t.id = f.run_id WHERE t.project_id = sqlc.arg(project_id)), 0)::bigint AS run_files,
    (COALESCE((SELECT sum(octet_length(l.data)) FROM task_run_log l JOIN task_runs t ON t.id = l.run_id WHERE t.project_id = sqlc.arg(project_id)), 0)
   + COALESCE((SELECT sum(octet_length(t.output)) FROM task_runs t WHERE t.project_id = sqlc.arg(project_id)), 0))::bigint AS run_logs,
    COALESCE((SELECT sum(octet_length(n.note) + COALESCE((SELECT sum(octet_length(c.path) + COALESCE(octet_length(c.old_path), 0) + COALESCE(octet_length(c.new_content), 0) + octet_length(c.diff))
                                                         FROM proposal_changes c WHERE c.revision_id = n.id AND NOT c.reused), 0))
              FROM proposal_revisions n JOIN proposals u ON u.id = n.proposal_id WHERE u.project_id = sqlc.arg(project_id)), 0)::bigint AS proposals,
    COALESCE((SELECT sum(octet_length(i.data)) FROM issue_images i WHERE i.project_id = sqlc.arg(project_id)), 0)::bigint AS issue_images,
    (COALESCE((SELECT sum(octet_length(c.data)) FROM project_covers c WHERE c.project_id = sqlc.arg(project_id)), 0)
   + COALESCE((SELECT sum(octet_length(w.data)) FROM wiki_images w WHERE w.project_id = sqlc.arg(project_id)), 0))::bigint AS covers,
    (COALESCE((SELECT sum(k.bytes) FROM change_checks k WHERE k.project_id = sqlc.arg(project_id)), 0)
   + COALESCE((SELECT sum(a.bytes) FROM analysis_report a WHERE a.project_id = sqlc.arg(project_id)), 0)
   + COALESCE((SELECT sum(a.bytes) FROM analysis_proposal_report a WHERE a.project_id = sqlc.arg(project_id)), 0)
   + COALESCE((SELECT sum(a.bytes) FROM test_report a WHERE a.project_id = sqlc.arg(project_id)), 0))::bigint AS checks,
    (COALESCE((SELECT t.bytes FROM project_text t WHERE t.project_id = sqlc.arg(project_id)), 0)
   + COALESCE((SELECT sum(octet_length(v.data)) FROM request_file_versions v WHERE v.project_id = sqlc.arg(project_id)), 0))::bigint AS texts;

-- name: GetStorageAlert :one
SELECT * FROM storage_alerts WHERE owner_kind = $1 AND owner_id = $2;

-- name: SaveStorageAlert :exec
INSERT INTO storage_alerts (owner_kind, owner_id, level, mailed, updated_at) VALUES ($1, $2, $3, $4, now())
ON CONFLICT (owner_kind, owner_id) DO UPDATE SET level = EXCLUDED.level, mailed = EXCLUDED.mailed, updated_at = now();

-- name: CloseStorageNotices :exec
UPDATE notifications SET state = 'hecha', done_at = now() WHERE kind = 'espacio' AND subject = $1 AND state <> 'hecha';

-- name: ListStorageRecipients :many
-- A quién avisar y a qué dirección: la verificada de la cuenta, la demostrada o la de sus preferencias.
SELECT u.id, u.handle, u.display_name,
       COALESCE(NULLIF(u.email, ''), (SELECT e.email FROM account_emails e WHERE e.user_id = u.id ORDER BY e.verified_at DESC LIMIT 1),
                NULLIF(pr.email, ''), '')::text AS email
FROM users u LEFT JOIN notification_prefs pr ON pr.user_id = u.id
WHERE u.id = ANY (sqlc.arg(user_ids)::uuid[]) AND u.kind = 'person' AND u.disabled_at IS NULL;

-- name: ListOrgOwnerIDs :many
SELECT user_id FROM org_members WHERE org_id = $1 AND role = 'owner';

-- name: GetStorageGrant :one
SELECT limit_mb FROM storage_grants WHERE user_id = $1;

-- name: GetStorageGrantOfOrg :one
-- El tope que tiene quien creó la organización, si la administración le puso uno.
SELECT g.limit_mb FROM storage_grants g JOIN org_origins o ON o.created_by = g.user_id WHERE o.organization_id = $1;

-- name: SaveStorageGrant :exec
INSERT INTO storage_grants (user_id, limit_mb, set_by, updated_at) VALUES ($1, $2, $3, now())
ON CONFLICT (user_id) DO UPDATE SET limit_mb = EXCLUDED.limit_mb, set_by = EXCLUDED.set_by, updated_at = now();

-- name: DeleteStorageGrant :exec
DELETE FROM storage_grants WHERE user_id = $1;

-- name: ListStorageHolds :many
-- Lo apartado, por proyecto (el uuid cero: sin proyecto). Una sola consulta: el total y lo de cada proyecto tienen que salir de la
-- misma foto, o una subida que suelta entre dos lecturas deja topes que suman más que el del dueño.
SELECT COALESCE(project_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS project_id, sum(bytes)::bigint AS bytes
FROM storage_holds WHERE org_id = ANY (sqlc.arg(org_ids)::uuid[]) AND expires_at > now() GROUP BY 1;

-- name: PutStorageHold :exec
INSERT INTO storage_holds (import_id, org_id, bytes, expires_at)
VALUES (sqlc.arg(import_id), sqlc.arg(org_id), sqlc.arg(bytes), now() + make_interval(secs => sqlc.arg(ttl_seconds)::int))
ON CONFLICT (import_id) DO UPDATE SET org_id = EXCLUDED.org_id, bytes = EXCLUDED.bytes, expires_at = EXCLUDED.expires_at;

-- name: PutLandHold :exec
INSERT INTO storage_holds (import_id, org_id, project_id, bytes, expires_at)
VALUES (sqlc.arg(import_id), sqlc.arg(org_id), sqlc.arg(project_id)::uuid, sqlc.arg(bytes), now() + make_interval(secs => sqlc.arg(ttl_seconds)::int));

-- name: DropStorageHold :exec
DELETE FROM storage_holds WHERE import_id = $1;

-- name: SetStorageOwnerFull :exec
-- La marca de «el dueño llegó a su tope», que mira cada texto nuevo (accounts.TextLimit).
UPDATE project_storage SET owner_full = sqlc.arg(owner_full)::boolean
WHERE project_id = ANY (sqlc.arg(project_ids)::uuid[]) AND owner_full <> sqlc.arg(owner_full)::boolean;

-- name: ProjectOwnerFull :one
SELECT EXISTS (SELECT 1 FROM project_storage WHERE project_id = $1 AND owner_full)::boolean;
