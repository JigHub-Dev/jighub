-- +goose Up
-- Se retiran los tableros de planificación. Es irreversible, así que antes se comprueba que no queda ningún dato suyo: con
-- una sola fila, la migración falla y la transacción entera se deshace. board_numbers no cuenta: solo recuerda el último
-- número que dio cada organización, también cuando ya no le queda ningún tablero.

-- La comprobación tiene que ver todas las filas, sea cual sea el rol y el contexto de la sesión. Con la RLS forzada, contar
-- puede dar cero habiendo filas: se deja de forzar aquí (la dueña las ve todas; si la sesión no es la dueña, falla) y, con
-- row_security en off, una consulta que aún fuera a filtrarse da un error en vez de callar. El ALTER bloquea cada tabla
-- hasta el final de la transacción: nada entra entre la comprobación y el borrado.
-- jighub:corte: la versión anterior lee y escribe los tableros.
-- +goose StatementBegin
DO $$
DECLARE
    tabla text;
    hay boolean;
    con_filas text[] := '{}';
BEGIN
    PERFORM set_config('row_security', 'off', true);
    FOREACH tabla IN ARRAY ARRAY['boards', 'board_items', 'board_fields', 'board_options', 'board_iterations', 'board_values',
        'board_views', 'board_user_views', 'board_view_defaults', 'board_rules', 'board_status_updates']
    LOOP
        EXECUTE format('ALTER TABLE %I NO FORCE ROW LEVEL SECURITY', tabla);
        EXECUTE format('SELECT EXISTS (SELECT 1 FROM %I)', tabla) INTO hay;
        IF hay THEN
            con_filas := con_filas || tabla;
        END IF;
    END LOOP;
    IF cardinality(con_filas) > 0 THEN
        RAISE EXCEPTION 'jighub: quedan datos de tableros de planificación (%) y esta versión los retira: no se ha borrado nada. Borra esos tableros con la versión anterior y vuelve a actualizar.',
            array_to_string(con_filas, ', ');
    END IF;
    PERFORM set_config('row_security', 'on', true);
END $$;
-- +goose StatementEnd

SELECT set_config('jighub.bypass', 'on', true);

-- Las reglas que movían o archivaban en un tablero se quedan, apagadas: ya no señalan nada (sin tableros, su columna había
-- quedado vacía). Sus líneas del registro siguen igual.
UPDATE automation_rules SET enabled = false, disabled_reason = 'retirada' WHERE action IN ('move', 'archive');
-- jighub:corte: la versión anterior lee estas columnas.
ALTER TABLE automation_rules DROP COLUMN board_id, DROP COLUMN field_id, DROP COLUMN option_id;

-- La papelera deja de ser también de un tablero.
-- jighub:corte: la versión anterior lee y escribe trash_entries.board_id.
ALTER TABLE trash_entries DROP CONSTRAINT trash_entries_de_uno, DROP COLUMN board_id;

-- El traspaso de un proyecto, sin las tarjetas de tablero.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_traspasar_proyecto(proyecto uuid, origen uuid, destino uuid, quien uuid)
RETURNS void LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    nombre text;
    directos jsonb;
BEGIN
    SELECT slug INTO nombre FROM projects WHERE id = proyecto AND org_id = origen;
    IF nombre IS NULL THEN
        RAISE EXCEPTION 'el proyecto ya no está en esa organización' USING ERRCODE = 'no_data_found';
    END IF;

    -- Se conservan los accesos dados persona a persona. Fuera los de agentes de la organización de origen, los de cuentas que
    -- el destino tiene bloqueadas y todos los de equipos.
    SELECT coalesce(jsonb_agg(to_jsonb(r)), '[]'::jsonb) INTO directos FROM project_roles r
    WHERE r.project_id = proyecto AND r.user_id IS NOT NULL
      AND r.user_id NOT IN (SELECT id FROM users WHERE responsible_org_id = origen)
      AND r.user_id NOT IN (SELECT user_id FROM org_blocks WHERE org_id = destino);
    DELETE FROM project_roles WHERE project_id = proyecto;

    UPDATE org_invitations SET revoked_at = now() WHERE project_id = proyecto AND used_at IS NULL AND revoked_at IS NULL;
    UPDATE org_member_invites SET outcome = 'revoked', closed_at = now() WHERE project_id = proyecto AND outcome IS NULL;

    -- Lo que la organización de origen configuró y sigue actuando solo.
    DELETE FROM trust_policies WHERE project_id = proyecto;
    DELETE FROM webhooks WHERE project_id = proyecto;
    DELETE FROM project_mirrors WHERE project_id = proyecto;
    DELETE FROM project_deploy_keys WHERE project_id = proyecto;
    DELETE FROM runner_projects WHERE project_id = proyecto;
    DELETE FROM task_secret_runners WHERE project_id = proyecto;
    DELETE FROM task_accepts WHERE project_id = proyecto;
    DELETE FROM task_secrets WHERE project_id = proyecto;
    DELETE FROM automation_rules WHERE project_id = proyecto;
    DELETE FROM purge_requests WHERE project_id = proyecto;
    DELETE FROM proposal_auto_merges WHERE project_id = proyecto; -- quien pidió unirla sola pudo perder el acceso
    DELETE FROM project_sites WHERE project_id = proyecto AND blocked_at IS NULL; -- uno apagado por la administración se queda así

    -- Dónde lo enseñaba la organización de origen.
    DELETE FROM collection_items i USING collections c WHERE i.project_id = proyecto AND c.id = i.collection_id AND c.org_id = origen;
    DELETE FROM profile_pins WHERE project_id = proyecto AND owner_org_id = origen;
    DELETE FROM environment_deployers WHERE project_id = proyecto AND user_id IN (SELECT id FROM users WHERE responsible_org_id = origen);
    UPDATE issue_queue SET holder = '', holder_user = NULL, holder_owner = NULL, holder_assigned = false, taken_at = NULL, expires_at = NULL
    WHERE project_id = proyecto AND holder <> '' AND (holder_owner = origen OR holder_user IN (SELECT id FROM users WHERE responsible_org_id = origen));

    -- Lo interno pasa a privado: en el destino lo vería gente que antes no.
    UPDATE projects SET org_id = destino, visibility = CASE WHEN visibility = 'internal' THEN 'private' ELSE visibility END,
        jig_org = NULL WHERE id = proyecto;
    PERFORM jighub_mover_filas(proyecto, destino);

    -- Lo que tiene org_id propio y es historia del proyecto.
    UPDATE project_imports SET org_id = destino, token_sealed = NULL, token_expires_at = NULL, ssh_key_sealed = NULL WHERE project_id = proyecto;
    PERFORM jighub_mover_filas(proyecto, destino, 'project_imports', format('project_id = %L::uuid', proyecto));
    UPDATE migrations SET org_id = destino, token_sealed = NULL, token_expires_at = NULL WHERE project_id = proyecto;
    PERFORM jighub_mover_filas(proyecto, destino, 'migrations', format('project_id = %L::uuid', proyecto));

    -- Las etiquetas de la organización de origen puestas en el proyecto pasan a ser etiquetas del proyecto.
    UPDATE labels SET org_id = destino WHERE project_id = proyecto;
    INSERT INTO labels (org_id, project_id, name, color, description)
    SELECT destino, proyecto, l.name, l.color, l.description FROM labels l
    WHERE l.project_id IS NULL AND l.org_id = origen
      AND EXISTS (SELECT 1 FROM label_applications a WHERE a.label_id = l.id AND a.project_id = proyecto)
    ON CONFLICT DO NOTHING;
    INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by, applied_at)
    SELECT nueva.id, a.project_id, a.subject_kind, a.subject_key, a.applied_by, a.applied_at
    FROM label_applications a
    JOIN labels vieja ON vieja.id = a.label_id AND vieja.project_id IS NULL AND vieja.org_id = origen
    JOIN labels nueva ON nueva.project_id = proyecto AND lower(nueva.name) = lower(vieja.name)
    WHERE a.project_id = proyecto
    ON CONFLICT DO NOTHING;
    DELETE FROM label_applications a USING labels vieja
    WHERE a.project_id = proyecto AND vieja.id = a.label_id AND vieja.project_id IS NULL AND vieja.org_id = origen;

    INSERT INTO project_roles (org_id, project_id, user_id, role, created_by, created_at)
    SELECT destino, proyecto, (d ->> 'user_id')::uuid, d ->> 'role', (d ->> 'created_by')::uuid, (d ->> 'created_at')::timestamptz
    FROM jsonb_array_elements(directos) AS d;
    -- Como en un alta: quien lo trae queda como su dueño.
    INSERT INTO project_roles (org_id, project_id, user_id, role, created_by) VALUES (destino, proyecto, quien, 'owner', quien)
    ON CONFLICT (project_id, user_id) WHERE user_id IS NOT NULL DO UPDATE SET role = 'owner';

    DELETE FROM project_redirects WHERE org_id = destino AND slug = nombre AND project_id = proyecto; -- vuelve a casa
    INSERT INTO project_redirects (org_id, slug, project_id, transferred_by) VALUES (origen, nombre, proyecto, quien)
    ON CONFLICT (org_id, slug) DO UPDATE SET project_id = EXCLUDED.project_id, transferred_by = EXCLUDED.transferred_by,
        created_at = now(), settled_at = NULL;
END $$;
-- +goose StatementEnd

-- jighub:corte: la versión anterior lee y escribe los tableros.
DROP TABLE board_view_defaults, board_user_views, board_status_updates, board_values, board_rules, board_views,
    board_iterations, board_options, board_items, board_fields, boards, board_numbers;

-- Las funciones de sus disparadores, que no caen con las tablas.
-- jighub:corte: solo las llamaban los disparadores de las tablas que se acaban de borrar.
DROP FUNCTION IF EXISTS jighub_org_de_board_view_defaults(), jighub_org_de_board_user_views(), jighub_org_de_board_status_updates(),
    jighub_org_de_board_values(), jighub_org_de_board_rules(), jighub_org_de_board_views(), jighub_org_de_board_iterations(),
    jighub_org_de_board_options(), jighub_org_de_board_items(), jighub_org_de_board_fields();

-- +goose Down
-- No hay vuelta atrás: los tableros no existen desde esta versión.
