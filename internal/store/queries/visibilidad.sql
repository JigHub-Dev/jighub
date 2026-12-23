-- La visibilidad y jig (internal/accounts/visibilidad.go).

-- name: LockProjectVisibility :one
SELECT * FROM projects WHERE id = $1 FOR NO KEY UPDATE;

-- jig tiene un solo interruptor por proyecto aunque lo registren varias organizaciones (con rls.Maintenance): lo que dice cada
-- fila que manda en él. No cuenta la que la sincronización con jigd duplicó en la organización principal cuando el proyecto ya
-- estaba registrado en otra: privada, sin autor y sin que nadie le haya puesto nunca la visibilidad. Se queda como está; solo
-- deja de mandar en jig.
-- Que alguien se la puso lo dice una línea de la auditoría con su identificador o, para las de antes de llevarlo, con
-- cualquiera de los nombres que ha tenido, en las organizaciones donde ha estado. En la duda cuenta, y manda lo privado: un
-- nombre que antes fue de otro, o una línea que por el nombre también podría ser de otro, no la sacan. Apartada en cuarentena
-- o cerrada al restaurar cuenta siempre.
-- En modo privado (internal/politica) jig no tiene nada público: todas cuentan como privadas.
-- Lo que jighub tiene cerrado a todos (authz.Resource.Closed: en cuarentena o borrado que un respaldo trajo de vuelta) es privado
-- en jig. Lo que retiran la moderación y las suspensiones ya se guarda como privado.
-- name: ListJigdProjectVisibility :many
SELECT (CASE WHEN p.quarantined_at IS NOT NULL OR p.restore_closed_at IS NOT NULL
    OR EXISTS (SELECT 1 FROM instance_settings WHERE key = 'modo_privado' AND value = 'true') THEN 'private' ELSE p.visibility END)::text AS visibility FROM projects p
WHERE p.jigd_project = $1
  AND NOT p.jigd_doubt_taken -- en duda y el nombre ya es de otra fila: no cuenta
  AND NOT (p.visibility = 'private' AND p.created_by IS NULL AND p.quarantined_at IS NULL AND p.restore_closed_at IS NULL
    AND EXISTS (SELECT 1 FROM projects o WHERE o.jigd_project = p.jigd_project AND o.org_id <> p.org_id AND o.created_at < p.created_at)
    AND NOT EXISTS (SELECT 1 FROM audit_events a WHERE a.action = 'project.visibility' AND a.project_id = p.id)
    AND NOT EXISTS (SELECT 1 FROM audit_events a WHERE a.action = 'project.visibility' AND a.resource_kind = 'project'
        AND (a.org_id = p.org_id OR a.org_id IN (SELECT d.org_id FROM project_redirects d WHERE d.project_id = p.id))
        AND (jighub_clave(a.resource_id) = jighub_clave(p.slug)
            OR jighub_clave(a.resource_id) IN (SELECT jighub_clave(n.slug) FROM renamed_names n WHERE n.kind = 'project' AND n.subject = p.id)
            OR jighub_clave(a.resource_id) IN (SELECT jighub_clave(d.slug) FROM project_redirects d WHERE d.project_id = p.id))));

-- El proyecto de jig que registró la fila (identidad.go).
-- name: SetProjectJigdCreated :exec
UPDATE projects SET jigd_created_ms = COALESCE(jigd_created_ms, NULLIF(sqlc.arg(created_ms)::bigint, 0)),
    jigd_project_id = COALESCE(jigd_project_id, NULLIF(sqlc.arg(project_id)::text, ''))
WHERE id = sqlc.arg(id);

-- El identificador que jig da a esos nombres según las filas que no están en duda: es lo que va en el token (con
-- rls.Maintenance: el nombre ya está en el alcance, sea de la organización que sea).
-- name: ListJigProjectIDs :many
SELECT DISTINCT jigd_project, jigd_project_id::text AS project_id FROM projects
WHERE jigd_project = ANY(sqlc.arg(names)::text[]) AND jigd_project_id IS NOT NULL AND jigd_doubt_ms IS NULL;

-- En jig ese nombre es hoy otro proyecto: la fila queda en duda, privada, hasta que alguien decida.
-- name: HoldProject :execrows
UPDATE projects SET jigd_doubt_ms = sqlc.arg(seen_ms)::bigint, jigd_doubt_visibility = visibility, visibility = 'private',
    jigd_doubt_taken = sqlc.arg(taken)
WHERE id = sqlc.arg(id) AND jigd_project = sqlc.arg(jigd_project) AND jigd_doubt_ms IS NULL;

-- name: SeeProjectDoubt :exec
UPDATE projects SET jigd_doubt_ms = sqlc.arg(seen_ms)::bigint, jigd_doubt_taken = sqlc.arg(taken) WHERE id = sqlc.arg(id) AND jigd_doubt_ms IS NOT NULL;

-- Vuelve a enlazar con SU proyecto de jig una fila en duda o desligada (quien llama comprueba que es el mismo). La huella
-- anotada no cambia; solo se anota la que falte. La visibilidad no sube.
-- name: ReleaseProject :execrows
UPDATE projects SET jigd_project = sqlc.arg(jigd_project), jigd_created_ms = COALESCE(jigd_created_ms, sqlc.arg(created_ms)::bigint),
    jigd_project_id = COALESCE(jigd_project_id, NULLIF(sqlc.arg(project_id)::text, '')),
    jigd_doubt_ms = NULL, jigd_doubt_visibility = NULL, jigd_doubt_taken = false, jigd_unlinked_name = NULL,
    jig_org = NULL -- el proyecto de jig de ahora no sabe de quién es (D102)
WHERE id = sqlc.arg(id) AND (jigd_doubt_ms IS NOT NULL OR jigd_unlinked_name IS NOT NULL) AND restore_closed_at IS NULL;

-- «Es otro proyecto»: la fila deja el nombre, y lo recuerda junto con la huella para volver solo a ese mismo.
-- name: UnlinkProject :execrows
UPDATE projects SET jigd_unlinked_name = jigd_project, jigd_project = sqlc.arg(new_name),
    jigd_doubt_ms = NULL, jigd_doubt_visibility = NULL, jigd_doubt_taken = false
WHERE id = sqlc.arg(id) AND jigd_project = sqlc.arg(old_name) AND jigd_doubt_ms IS NOT NULL AND restore_closed_at IS NULL;

-- Los nombres de jig que jighub no toca hasta que se decida (con rls.Maintenance).
-- name: ListHeldJigdNames :many
SELECT DISTINCT jigd_project FROM projects WHERE jigd_doubt_ms IS NOT NULL AND NOT jigd_doubt_taken;

-- name: ListActiveInstanceAdmins :many
SELECT id FROM users WHERE is_instance_admin AND disabled_at IS NULL AND kind = 'person';

-- Lo que jighub leyó de jig para una fila que ya no apunta con seguridad a su proyecto: se quita, y se vuelve a leer si era el
-- mismo. Los eventos, avisos y corridas, solo desde que existe el proyecto de ahora (`since_ms`).
-- name: PurgeCodeFiles :exec
DELETE FROM code_file WHERE project_id = $1;

-- name: PurgeCodeIndexState :exec
DELETE FROM code_index_state WHERE project_id = $1;

-- name: PurgeSymbolFiles :exec
DELETE FROM symbol_file WHERE project_id = $1;

-- name: PurgeSymbolDefs :exec
DELETE FROM symbol_def WHERE project_id = $1;

-- name: PurgeTrunkIndex :exec
DELETE FROM trunk_index WHERE project_id = $1;

-- name: PurgeTrunkIndexState :exec
DELETE FROM trunk_index_state WHERE project_id = $1;

-- El disparador de path_touch solo escribe: sin esto la búsqueda enseñaría los nombres de archivo del proyecto de jig anterior.
-- name: PurgePathCurrent :exec
DELETE FROM path_current WHERE project_id = $1;

-- name: PurgeGallery :exec
DELETE FROM project_gallery WHERE project_id = $1;

-- name: PurgeFacets :exec
DELETE FROM project_facets WHERE project_id = $1;

-- name: PurgeAuthorshipSince :exec
DELETE FROM change_authorship WHERE project_id = sqlc.arg(project_id) AND created_at >= to_timestamp(sqlc.arg(since_ms)::bigint / 1000.0);

-- name: PurgeVerifyRunsSince :exec
DELETE FROM verify_runs WHERE project_id = sqlc.arg(project_id) AND run_ms >= sqlc.arg(since_ms)::bigint;

-- name: PurgeJigNoticesSince :exec
DELETE FROM notifications n USING events e
WHERE n.event_id = e.id AND e.project_id = sqlc.arg(project_id)::uuid AND e.kind = ANY(sqlc.arg(kinds)::text[])
  AND e.created_at >= to_timestamp(sqlc.arg(since_ms)::bigint / 1000.0);

-- name: PurgeJigEventsSince :exec
DELETE FROM events WHERE project_id = sqlc.arg(project_id)::uuid AND kind = ANY(sqlc.arg(kinds)::text[])
  AND created_at >= to_timestamp(sqlc.arg(since_ms)::bigint / 1000.0);

-- Todas las copias de un proyecto, y las copias de estas, estén donde estén (con rls.Maintenance).
-- name: ListCopyJigdProjects :many
WITH RECURSIVE copias AS (
    SELECT c.id, c.jigd_project FROM projects c WHERE c.origin_project_id = sqlc.arg(origin_id)::uuid
    UNION
    SELECT p.id, p.jigd_project FROM projects p JOIN copias ON p.origin_project_id = copias.id
)
SELECT jigd_project FROM copias;

-- Lo que jighub ya cerró y falta que jig lo sepa. Lo apunta el disparador `jighub_apunta_cierre`; esto es para lo que no cambia
-- ninguna fila (jig abierto de más, o sin contestar).
-- Es un cierre de verdad aunque ya hubiera algo que solo comprobar: sale de los tokens. La versión nueva lo protege de una
-- confirmación que hubiera leído antes.
-- name: AddPendingClose :exec
INSERT INTO jig_pending_closes (jigd_project) VALUES ($1)
ON CONFLICT (jigd_project) DO UPDATE SET confirm_only = false, version = EXCLUDED.version;

-- No se sabe si jig está abierto: se comprueba, sin sacarlo de los tokens.
-- name: AddPendingCheck :exec
INSERT INTO jig_pending_closes (jigd_project, confirm_only) VALUES ($1, true) ON CONFLICT DO NOTHING;

-- El apunte que hay antes de leer la visibilidad; 0 si no hay.
-- name: PendingCloseVersion :one
SELECT COALESCE((SELECT version FROM jig_pending_closes WHERE jigd_project = $1), 0)::bigint;

-- Solo lo confirmado: un apunte posterior a esa lectura se queda.
-- name: DeletePendingClose :exec
DELETE FROM jig_pending_closes WHERE jigd_project = $1 AND version = $2;

-- Todo lo que hay que confirmar, los cierres primero.
-- name: ListPendingCloses :many
SELECT jigd_project FROM jig_pending_closes ORDER BY confirm_only, since;

-- Los cierres de verdad, sin lo que solo se comprueba: lo que no entra en ningún token.
-- name: ListCutoffCloses :many
SELECT jigd_project FROM jig_pending_closes WHERE NOT confirm_only;

-- name: IsClosePending :one
SELECT EXISTS (SELECT 1 FROM jig_pending_closes WHERE jigd_project = $1);

-- El turno para escribir en jig la visibilidad de un proyecto: uno a la vez entre todos los procesos, sin transacción ni
-- conexión tomada mientras jig contesta. Quien ya lo tiene lo renueva; uno vencido se puede tomar. 0 filas: lo tiene otro.
-- name: TakeVisibilityTurn :execrows
INSERT INTO jig_visibility_turns (jigd_project, holder, expires_at)
VALUES (sqlc.arg(jigd_project), sqlc.arg(holder), now() + sqlc.arg(ttl_ms)::bigint * interval '1 millisecond')
ON CONFLICT (jigd_project) DO UPDATE SET holder = EXCLUDED.holder, expires_at = EXCLUDED.expires_at
WHERE jig_visibility_turns.holder = EXCLUDED.holder OR jig_visibility_turns.expires_at <= now();

-- name: ReleaseVisibilityTurn :exec
DELETE FROM jig_visibility_turns WHERE jigd_project = $1 AND holder = $2;
