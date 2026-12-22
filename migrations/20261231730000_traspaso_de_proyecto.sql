-- +goose Up
-- jighub:compatible: tabla nueva y vacía, funciones que solo llama esta versión y disparadores que sin filas en
-- project_redirects no rechazan nada.
-- Traspaso de un proyecto a otra dueña (docs/diseno/traspaso-de-proyecto.md). La dirección vieja queda reservada para
-- siempre: apunta al proyecto (project_id nulo si después se borró) y nadie más puede ocuparla.
CREATE TABLE project_redirects (
    org_id         uuid        NOT NULL REFERENCES organizations (id) ON DELETE CASCADE, -- la dueña de antes
    slug           text        NOT NULL,
    project_id     uuid        REFERENCES projects (id) ON DELETE SET NULL,
    transferred_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    settled_at     timestamptz, -- repasadas las filas que entraron mientras se traspasaba
    PRIMARY KEY (org_id, slug)
);
CREATE INDEX project_redirects_project_idx ON project_redirects (project_id);
SELECT jighub_rls_aplicar('project_redirects', NULL, NULL, 'estricta');

-- Nadie ocupa la dirección vieja: ni un alta, ni una reserva, ni una importación. Solo vuelve el mismo proyecto.
-- +goose StatementBegin
CREATE FUNCTION jighub_direccion_reservada() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    mismo uuid;
BEGIN
    IF TG_TABLE_NAME = 'projects' THEN
        mismo := NEW.id;
        -- Un alta que choca con una fila que ya está (ON CONFLICT) no crea nada.
        IF TG_OP = 'INSERT' AND EXISTS (SELECT 1 FROM projects WHERE org_id = NEW.org_id AND jigd_project = NEW.jigd_project) THEN
            RETURN NEW;
        END IF;
    END IF;
    IF EXISTS (SELECT 1 FROM project_redirects r WHERE r.org_id = NEW.org_id AND r.slug = NEW.slug
               AND (mismo IS NULL OR r.project_id IS DISTINCT FROM mismo)) THEN
        RAISE EXCEPTION 'esa dirección es de un proyecto que se traspasó' USING ERRCODE = 'unique_violation',
            CONSTRAINT = 'jighub_direccion_reservada';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin filas en project_redirects no rechaza nada de lo que escribe la versión anterior
CREATE TRIGGER jighub_direccion_reservada BEFORE INSERT OR UPDATE OF slug, org_id ON projects
    FOR EACH ROW EXECUTE FUNCTION jighub_direccion_reservada();
-- jighub:compatible: igual que el de projects
CREATE TRIGGER jighub_direccion_reservada BEFORE INSERT ON project_reservations
    FOR EACH ROW EXECUTE FUNCTION jighub_direccion_reservada();
-- jighub:compatible: igual que el de projects
CREATE TRIGGER jighub_direccion_reservada BEFORE INSERT ON project_imports
    FOR EACH ROW EXECUTE FUNCTION jighub_direccion_reservada();

-- Pone org_id = nueva en toda tabla que lo copia de su fila padre (las de jighub_rls_aplicar), bajando desde projects o desde
-- la tabla `padre` con las filas de `filtro`. Se lee del disparador `a_org_id`, así que una tabla nueva entra sola. Lo que
-- autoriza a máquinas o guarda secretos no viaja: lo que no sea ya de la nueva dueña se borra.
-- +goose StatementBegin
CREATE FUNCTION jighub_mover_filas(proyecto uuid, nueva uuid, padre text DEFAULT 'projects', filtro text DEFAULT NULL)
RETURNS void LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    hija record;
    cond text;
BEGIN
    FOR hija IN
        SELECT c.relname::text AS tabla, m.partes[2] AS columna
        FROM pg_trigger t
        JOIN pg_class c ON c.oid = t.tgrelid
        JOIN pg_proc f ON f.oid = t.tgfoid
        CROSS JOIN LATERAL (SELECT regexp_match(f.prosrc, 'FROM\s+(\w+)\s+WHERE\s+id\s*=\s*NEW\.(\w+)') AS partes) m
        WHERE t.tgname = 'a_org_id' AND NOT c.relispartition AND m.partes[1] = padre AND c.relname <> padre
          AND c.relnamespace = (SELECT relnamespace FROM pg_class WHERE oid = 'projects'::regclass)
        ORDER BY c.relname
    LOOP
        IF padre = 'projects' THEN
            cond := format('%I = %L::uuid', hija.columna, proyecto);
        ELSE
            cond := format('%I IN (SELECT id FROM %I WHERE %s)', hija.columna, padre, filtro);
        END IF;
        IF hija.tabla IN ('runner_projects', 'task_secrets', 'task_secret_runners', 'task_accepts') THEN
            EXECUTE format('DELETE FROM %I WHERE (%s) AND org_id IS DISTINCT FROM %L::uuid', hija.tabla, cond, nueva);
        ELSE
            EXECUTE format('UPDATE %I SET org_id = %L::uuid WHERE (%s) AND org_id IS DISTINCT FROM %L::uuid', hija.tabla, nueva, cond, nueva);
            PERFORM jighub_mover_filas(proyecto, nueva, hija.tabla, cond);
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

-- El traspaso entero en la base. Quien lo llama ya autorizó, tiene los cerrojos de las dos organizaciones y de la fila del
-- proyecto, y va en mantenimiento.
-- +goose StatementBegin
CREATE FUNCTION jighub_traspasar_proyecto(proyecto uuid, origen uuid, destino uuid, quien uuid)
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
    DELETE FROM board_items WHERE project_id = proyecto;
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

-- Lo que se estaba escribiendo mientras se traspasaba pudo entrar con la organización de antes: se repasa una vez, pasado un
-- rato (la cola, en mantenimiento).
-- +goose StatementBegin
CREATE FUNCTION jighub_asentar_traspasos() RETURNS void LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    t record;
BEGIN
    FOR t IN
        SELECT r.org_id AS antes, r.slug, p.id AS proyecto, p.org_id AS ahora
        FROM project_redirects r JOIN projects p ON p.id = r.project_id
        WHERE r.settled_at IS NULL AND r.created_at < now() - interval '2 minutes'
        FOR UPDATE OF r SKIP LOCKED
    LOOP
        PERFORM jighub_mover_filas(t.proyecto, t.ahora);
        UPDATE project_redirects SET settled_at = now() WHERE org_id = t.antes AND slug = t.slug;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION jighub_asentar_traspasos();
DROP FUNCTION jighub_traspasar_proyecto(uuid, uuid, uuid, uuid);
DROP FUNCTION jighub_mover_filas(uuid, uuid, text, text);
DROP TRIGGER jighub_direccion_reservada ON project_imports;
DROP TRIGGER jighub_direccion_reservada ON project_reservations;
DROP TRIGGER jighub_direccion_reservada ON projects;
DROP FUNCTION jighub_direccion_reservada();
SELECT jighub_rls_quitar('project_redirects');
DROP TABLE project_redirects;
