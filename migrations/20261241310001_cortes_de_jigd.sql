-- +goose Up
-- Cortar en jigd lo ya firmado (docs/diseno/tokens-con-sso.md). Lo que jighub firmó para una cuenta vale 5 minutos: cuando algo
-- le quita acceso, la base lo apunta aquí en la misma transacción, venga de donde venga el cambio, e internal/cortejigd se lo
-- dice a jigd (token_revoke) y borra el apunte. Cortar de más es barato: quien aún puede pide otro y recibe lo que le toca.
-- jighub:compatible: tabla, funciones y disparadores nuevos; el binario anterior no lee la tabla.

-- A quién: un nombre ya resuelto, un equipo o una organización cuya gente saca quien manda el corte (esas tablas van por
-- organización), o un proyecto de jig que se cierra, y entonces solo quien lo llevaba en un token. `todos`: también quien
-- llevaba `all:` (al retirarlo; en lo demás quien administra lo sigue alcanzando). Mandado el corte, la fila se queda hasta que
-- vence todo lo anterior: es como quien firma sabe que algo se cerró mientras calculaba (`xid`, contra su foto).
CREATE TABLE jigd_cortes (
    id           bigserial PRIMARY KEY,
    sub          text,
    equipo       uuid,
    organizacion uuid,
    jigd         text,
    todos        boolean NOT NULL DEFAULT false,
    xid          xid8 NOT NULL DEFAULT pg_current_xact_id(),
    creado       timestamptz NOT NULL DEFAULT now(),
    hecho        timestamptz
);
CREATE INDEX jigd_cortes_jigd_idx ON jigd_cortes (jigd) WHERE jigd IS NOT NULL;

-- Qué alcanza cada token hacia jigd que sigue vigente: lo apunta quien firma antes de entregarlo. Sin esto, cerrar un proyecto
-- solo se podría cortar a lo grueso, y alternar la visibilidad de uno propio molestaría a quien no tiene nada que ver.
CREATE TABLE jigd_emitidos (
    id        bigserial PRIMARY KEY,
    sub       text NOT NULL,
    jti       text NOT NULL,
    proyectos text[] NOT NULL,
    todos     boolean NOT NULL,
    vence     timestamptz NOT NULL
);
CREATE INDEX jigd_emitidos_proyectos_idx ON jigd_emitidos USING gin (proyectos);
CREATE INDEX jigd_emitidos_vence_idx ON jigd_emitidos (vence);

-- La cuenta, los agentes de los que responde y aquellos cuyo token emitió: un agente nunca vale más que quien responde por él,
-- y el de una organización vale mientras quien emitió su token pueda administrarlo.
-- +goose StatementBegin
CREATE FUNCTION jighub_cortar_cuenta(cuenta uuid) RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path FROM CURRENT AS $$
    INSERT INTO jigd_cortes (sub) SELECT handle FROM users
     WHERE id = cuenta OR responsible_user_id = cuenta
        OR (responsible_org_id IS NOT NULL AND id IN (SELECT user_id FROM api_tokens WHERE created_by = cuenta))
$$;
-- +goose StatementEnd

-- TG_ARGV[0] dice qué es la columna TG_ARGV[1] de la fila: cuenta, token, permiso (oauth), equipo, organizacion o proyecto
-- (se corta a quien lo lleva).
-- +goose StatementBegin
CREATE FUNCTION jighub_cortar() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    fila jsonb;
    ref uuid;
BEGIN
    IF TG_OP = 'DELETE' THEN
        fila := to_jsonb(OLD);
    ELSE
        fila := to_jsonb(NEW);
    END IF;
    ref := (fila ->> TG_ARGV[1])::uuid;
    IF ref IS NULL THEN
        RETURN NULL;
    END IF;
    IF TG_ARGV[0] = 'cuenta' THEN
        PERFORM jighub_cortar_cuenta(ref);
    ELSIF TG_ARGV[0] = 'token' THEN
        PERFORM jighub_cortar_cuenta(user_id) FROM api_tokens WHERE id = ref;
    ELSIF TG_ARGV[0] = 'permiso' THEN
        PERFORM jighub_cortar_cuenta(user_id) FROM oauth_grants WHERE id = ref;
    ELSIF TG_ARGV[0] = 'equipo' THEN
        INSERT INTO jigd_cortes (equipo) VALUES (ref);
    ELSIF TG_ARGV[0] = 'organizacion' THEN
        INSERT INTO jigd_cortes (organizacion) VALUES (ref);
    ELSE
        -- Parar el enjambre no toca la fila del proyecto: se bloquea aquí, para ir antes o después de un canje.
        PERFORM 1 FROM projects WHERE id = ref FOR NO KEY UPDATE;
        INSERT INTO jigd_cortes (jigd) SELECT jigd_project FROM projects WHERE id = ref;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- Un proyecto que se cierra: se corta solo a quien lo llevaba. Leer lo público sin alcance no necesita corte (jigd mira en cada
-- petición si sigue público). El disparador común a todo lo que jig tiene que cerrar es `jig_pending_closes`: lo apunta
-- `jighub_apunta_cierre` al pasar a privado, borrar o renombrar lo público, y ahí apunta quien quiera cerrarlo en jig por otra
-- razón; lo que se note allí corta también lo ya firmado. `confirm_only` no es un cierre.
-- +goose StatementBegin
CREATE FUNCTION jighub_cortar_cierre() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
    INSERT INTO jigd_cortes (jigd) VALUES (NEW.jigd_project);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER jigd_corte_cierre AFTER INSERT OR UPDATE ON jig_pending_closes
    FOR EACH ROW WHEN (NOT NEW.confirm_only) EXECUTE FUNCTION jighub_cortar_cierre();

-- Lo que allí no se apunta porque el proyecto no era público: bajado de interno a privado, retirado (cuarentena), traído de vuelta o en duda, traspasado,
-- renombrado en jig, archivado y borrado. Bajar desde público ya lo ve el de arriba (también al ocultar por moderación o
-- suspender una cuenta). Sin lista de columnas, como `jighub_apunta_cierre`.
-- +goose StatementBegin
CREATE FUNCTION jighub_cortar_proyecto() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        INSERT INTO jigd_cortes (jigd) VALUES (OLD.jigd_project);
    ELSIF OLD.quarantined_at IS NULL AND NEW.quarantined_at IS NOT NULL THEN
        INSERT INTO jigd_cortes (jigd, todos) VALUES (OLD.jigd_project, true);
    ELSIF (OLD.restore_closed_at IS NULL AND NEW.restore_closed_at IS NOT NULL)
        OR (OLD.jigd_doubt_ms IS NULL AND NEW.jigd_doubt_ms IS NOT NULL)
        OR (OLD.archived_at IS NULL AND NEW.archived_at IS NOT NULL)
        OR (OLD.visibility = 'internal' AND NEW.visibility = 'private')
        OR OLD.org_id <> NEW.org_id
        OR OLD.jigd_project IS DISTINCT FROM NEW.jigd_project THEN
        INSERT INTO jigd_cortes (jigd) VALUES (OLD.jigd_project);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER jigd_corte_proyecto AFTER UPDATE OR DELETE ON projects
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar_proyecto();

-- La papelera: programar el borrado, también de uno que ya estaba archivado.
-- +goose StatementBegin
CREATE FUNCTION jighub_cortar_papelera() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
    PERFORM 1 FROM projects WHERE id = NEW.project_id FOR NO KEY UPDATE; -- como al parar el enjambre
    INSERT INTO jigd_cortes (jigd) SELECT jigd_project FROM projects WHERE id = NEW.project_id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER jigd_corte_papelera AFTER INSERT ON project_deletions
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar_papelera();

-- La cuenta: desactivar, dar de baja, pausar, parar, cuarentena, cambiar de responsable o de nombre (el `sub` es el nombre).
-- +goose StatementBegin
CREATE FUNCTION jighub_cortar_al_cambiar_cuenta() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
    IF NEW.handle IS DISTINCT FROM OLD.handle THEN
        INSERT INTO jigd_cortes (sub) VALUES (OLD.handle);
    END IF;
    PERFORM jighub_cortar_cuenta(NEW.id);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER jigd_corte_cuenta AFTER UPDATE OF handle, disabled_at, deleted_at, paused_at, halted_at, quarantined_at, responsible_user_id, responsible_org_id, is_instance_admin ON users
    FOR EACH ROW WHEN ((OLD.handle, OLD.disabled_at, OLD.deleted_at, OLD.paused_at, OLD.halted_at, OLD.quarantined_at, OLD.responsible_user_id, OLD.responsible_org_id, OLD.is_instance_admin)
        IS DISTINCT FROM (NEW.handle, NEW.disabled_at, NEW.deleted_at, NEW.paused_at, NEW.halted_at, NEW.quarantined_at, NEW.responsible_user_id, NEW.responsible_org_id, NEW.is_instance_admin))
    EXECUTE FUNCTION jighub_cortar_al_cambiar_cuenta();
CREATE TRIGGER jigd_corte_suspension AFTER INSERT ON account_suspensions
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');

-- Las credenciales: revocar, borrar, recortar o vencer ya. Rotar el propio token revoca el anterior, así que también corta;
-- la rotación con gracia solo acorta el plazo y no corta.
CREATE TRIGGER jigd_corte_token AFTER UPDATE OF revoked_at, permissions, project_ids ON api_tokens
    FOR EACH ROW WHEN ((OLD.revoked_at, OLD.permissions, OLD.project_ids) IS DISTINCT FROM (NEW.revoked_at, NEW.permissions, NEW.project_ids))
    EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');
CREATE TRIGGER jigd_corte_token_vencido AFTER UPDATE OF expires_at ON api_tokens
    FOR EACH ROW WHEN (NEW.expires_at <= now() AND OLD.expires_at > now())
    EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');
CREATE TRIGGER jigd_corte_token_borrado AFTER DELETE ON api_tokens
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');
CREATE TRIGGER jigd_corte_permiso AFTER UPDATE OF revoked_at, scopes, project_ids, org_ids ON oauth_grants
    FOR EACH ROW WHEN ((OLD.revoked_at, OLD.scopes, OLD.project_ids, OLD.org_ids) IS DISTINCT FROM (NEW.revoked_at, NEW.scopes, NEW.project_ids, NEW.org_ids))
    EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');
CREATE TRIGGER jigd_corte_permiso_borrado AFTER DELETE ON oauth_grants
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');
CREATE TRIGGER jigd_corte_sso AFTER DELETE ON sso_token_authorizations
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');

-- Recorte y aprobación por organización.
CREATE TRIGGER jigd_corte_recorte AFTER INSERT ON api_token_org_cuts
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('token', 'token_id');
CREATE TRIGGER jigd_corte_aprobacion AFTER DELETE ON org_token_approvals
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('token', 'token_id');
CREATE TRIGGER jigd_corte_recorte_permiso AFTER INSERT ON oauth_grant_org_cuts
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('permiso', 'grant_id');
CREATE TRIGGER jigd_corte_aprobacion_permiso AFTER DELETE ON oauth_grant_org_approvals
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('permiso', 'grant_id');
CREATE TRIGGER jigd_corte_exige_aprobacion AFTER INSERT OR UPDATE ON org_token_approval_policy
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('organizacion', 'org_id');

-- Los roles: quitar o cambiar. Dar de más no corta.
CREATE TRIGGER jigd_corte_miembro_fuera AFTER DELETE ON org_members
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');
CREATE TRIGGER jigd_corte_miembro AFTER UPDATE OF role ON org_members
    FOR EACH ROW WHEN (OLD.role IS DISTINCT FROM NEW.role) EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');
CREATE TRIGGER jigd_corte_equipo_fuera AFTER DELETE ON team_members
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');
CREATE TRIGGER jigd_corte_equipo_padre AFTER UPDATE OF parent_team_id ON teams
    FOR EACH ROW WHEN (OLD.parent_team_id IS DISTINCT FROM NEW.parent_team_id) EXECUTE FUNCTION jighub_cortar('equipo', 'id');
CREATE TRIGGER jigd_corte_rol_fuera AFTER DELETE ON project_roles
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');
CREATE TRIGGER jigd_corte_rol_fuera_equipo AFTER DELETE ON project_roles
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('equipo', 'team_id');
CREATE TRIGGER jigd_corte_rol AFTER UPDATE OF role, custom_role_id, expires_at, fallback_role ON project_roles
    FOR EACH ROW WHEN ((OLD.role, OLD.custom_role_id, OLD.expires_at, OLD.fallback_role) IS DISTINCT FROM (NEW.role, NEW.custom_role_id, NEW.expires_at, NEW.fallback_role))
    EXECUTE FUNCTION jighub_cortar('cuenta', 'user_id');
CREATE TRIGGER jigd_corte_rol_equipo AFTER UPDATE OF role, custom_role_id, expires_at, fallback_role ON project_roles
    FOR EACH ROW WHEN ((OLD.role, OLD.custom_role_id, OLD.expires_at, OLD.fallback_role) IS DISTINCT FROM (NEW.role, NEW.custom_role_id, NEW.expires_at, NEW.fallback_role))
    EXECUTE FUNCTION jighub_cortar('equipo', 'team_id');
CREATE TRIGGER jigd_corte_rol_propio AFTER UPDATE OF permissions, base_role ON org_custom_roles
    FOR EACH ROW WHEN ((OLD.permissions, OLD.base_role) IS DISTINCT FROM (NEW.permissions, NEW.base_role))
    EXECUTE FUNCTION jighub_cortar('organizacion', 'org_id');
CREATE TRIGGER jigd_corte_rol_base_nuevo AFTER INSERT ON org_member_privileges
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('organizacion', 'org_id');
CREATE TRIGGER jigd_corte_rol_base AFTER UPDATE OF base_role ON org_member_privileges
    FOR EACH ROW WHEN (OLD.base_role IS DISTINCT FROM NEW.base_role) EXECUTE FUNCTION jighub_cortar('organizacion', 'org_id');
CREATE TRIGGER jigd_corte_tope AFTER INSERT OR UPDATE ON org_agent_ceiling
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('organizacion', 'org_id');
CREATE TRIGGER jigd_corte_troncos AFTER INSERT OR UPDATE ON agent_trunks
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('cuenta', 'agent_id');
CREATE TRIGGER jigd_corte_enjambre AFTER INSERT ON project_halts
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('proyecto', 'project_id');

-- +goose Down
DROP TRIGGER jigd_corte_enjambre ON project_halts;
DROP TRIGGER jigd_corte_troncos ON agent_trunks;
DROP TRIGGER jigd_corte_tope ON org_agent_ceiling;
DROP TRIGGER jigd_corte_rol_base ON org_member_privileges;
DROP TRIGGER jigd_corte_rol_base_nuevo ON org_member_privileges;
DROP TRIGGER jigd_corte_rol_propio ON org_custom_roles;
DROP TRIGGER jigd_corte_rol_equipo ON project_roles;
DROP TRIGGER jigd_corte_rol ON project_roles;
DROP TRIGGER jigd_corte_rol_fuera_equipo ON project_roles;
DROP TRIGGER jigd_corte_rol_fuera ON project_roles;
DROP TRIGGER jigd_corte_equipo_padre ON teams;
DROP TRIGGER jigd_corte_equipo_fuera ON team_members;
DROP TRIGGER jigd_corte_miembro ON org_members;
DROP TRIGGER jigd_corte_miembro_fuera ON org_members;
DROP TRIGGER jigd_corte_exige_aprobacion ON org_token_approval_policy;
DROP TRIGGER jigd_corte_aprobacion_permiso ON oauth_grant_org_approvals;
DROP TRIGGER jigd_corte_recorte_permiso ON oauth_grant_org_cuts;
DROP TRIGGER jigd_corte_aprobacion ON org_token_approvals;
DROP TRIGGER jigd_corte_recorte ON api_token_org_cuts;
DROP TRIGGER jigd_corte_sso ON sso_token_authorizations;
DROP TRIGGER jigd_corte_permiso_borrado ON oauth_grants;
DROP TRIGGER jigd_corte_permiso ON oauth_grants;
DROP TRIGGER jigd_corte_token_borrado ON api_tokens;
DROP TRIGGER jigd_corte_token_vencido ON api_tokens;
DROP TRIGGER jigd_corte_token ON api_tokens;
DROP TRIGGER jigd_corte_suspension ON account_suspensions;
DROP TRIGGER jigd_corte_cuenta ON users;
DROP TRIGGER jigd_corte_papelera ON project_deletions;
DROP TRIGGER jigd_corte_proyecto ON projects;
DROP TRIGGER jigd_corte_cierre ON jig_pending_closes;
DROP FUNCTION jighub_cortar_papelera();
DROP FUNCTION jighub_cortar_proyecto();
DROP FUNCTION jighub_cortar_cierre();
DROP FUNCTION jighub_cortar_al_cambiar_cuenta();
DROP FUNCTION jighub_cortar();
DROP FUNCTION jighub_cortar_cuenta(uuid);
DROP TABLE jigd_emitidos;
DROP TABLE jigd_cortes;
