-- +goose Up
-- Dos cambios que no cortaban lo ya firmado: rebajar a quien respalda a un agente (el de una organización vale mientras quien
-- emitió su token, aprobó su sesión o creó su política de CI pueda administrarla) y exigir revisión, que deja a todos sin
-- `land` en el proyecto.
-- jighub:compatible: solo se corta a más; ninguna escritura cambia ni se rechaza.

-- +goose StatementBegin
CREATE FUNCTION jighub_cortar_agentes_de(cuenta uuid, organizacion uuid) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    INSERT INTO jigd_cortes (sub) SELECT handle FROM users
     WHERE kind = 'agent' AND (responsible_user_id = cuenta
        OR (responsible_org_id = organizacion AND (id IN (SELECT user_id FROM api_tokens WHERE created_by = cuenta)
            OR id IN (SELECT user_id FROM oauth_grants WHERE approved_by = cuenta)
            OR id IN (SELECT agent_id FROM trust_policies WHERE created_by = cuenta))));
    PERFORM set_config('jighub.bypass', antes, true);
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cortar() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    fila jsonb;
    ref uuid;
    entera boolean;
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
    entera := TG_TABLE_NAME IN ('account_suspensions', 'org_token_approval_policy', 'project_halts')
        OR (TG_TABLE_NAME = 'org_members' AND TG_OP = 'DELETE');
    IF TG_ARGV[0] = 'token' THEN
        SELECT user_id INTO ref FROM api_tokens WHERE id = ref;
    ELSIF TG_ARGV[0] = 'permiso' THEN
        SELECT user_id INTO ref FROM oauth_grants WHERE id = ref;
    END IF;
    IF TG_ARGV[0] IN ('cuenta', 'token', 'permiso') THEN
        IF entera OR EXISTS (SELECT 1 FROM users WHERE id = ref AND kind = 'agent') THEN
            PERFORM jighub_cortar_cuenta(ref);
        ELSIF TG_TABLE_NAME IN ('org_members', 'team_members', 'project_roles') THEN
            -- A la persona no se la corta por un rol suelto, pero sus agentes y los que respalda no valen más que ella.
            PERFORM jighub_cortar_agentes_de(ref, (fila ->> 'org_id')::uuid);
        END IF;
    ELSIF TG_ARGV[0] = 'equipo' THEN
        INSERT INTO jigd_cortes (equipo, solo_agentes) VALUES (ref, NOT entera);
    ELSIF TG_ARGV[0] = 'organizacion' THEN
        INSERT INTO jigd_cortes (organizacion, solo_agentes) VALUES (ref, NOT entera);
    ELSE
        -- Parar el enjambre no toca la fila del proyecto: se bloquea aquí, para ir antes o después de un canje.
        PERFORM 1 FROM projects WHERE id = ref FOR NO KEY UPDATE;
        INSERT INTO jigd_cortes (jigd) SELECT jigd_project FROM projects WHERE id = ref;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- Solo al encenderla. Por proyecto: se corta a quien lo llevaba, también con `all:`. El cerrojo de la fila ordena esto con un
-- canje en curso, como al parar el enjambre.
-- +goose StatementBegin
CREATE FUNCTION jighub_cortar_revision() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
    fila jsonb := to_jsonb(NEW);
BEGIN
    IF NOT NEW.require_review OR (TG_OP = 'UPDATE' AND OLD.require_review) THEN
        RETURN NULL;
    END IF;
    PERFORM set_config('jighub.bypass', 'on', true);
    PERFORM 1 FROM projects WHERE id = (fila ->> 'project_id')::uuid OR org_id = (fila ->> 'org_id')::uuid ORDER BY id FOR NO KEY UPDATE;
    INSERT INTO jigd_cortes (jigd, todos) SELECT DISTINCT jigd_project, true FROM projects
     WHERE id = (fila ->> 'project_id')::uuid OR org_id = (fila ->> 'org_id')::uuid;
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER jigd_corte_revision_org AFTER INSERT OR UPDATE OF require_review ON org_rules
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar_revision();
CREATE TRIGGER jigd_corte_revision_proyecto AFTER INSERT OR UPDATE OF require_review ON project_rules
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar_revision();

-- +goose Down
DROP TRIGGER jigd_corte_revision_proyecto ON project_rules;
DROP TRIGGER jigd_corte_revision_org ON org_rules;
DROP FUNCTION jighub_cortar_revision();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cortar() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    fila jsonb;
    ref uuid;
    entera boolean;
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
    entera := TG_TABLE_NAME IN ('account_suspensions', 'org_token_approval_policy', 'project_halts')
        OR (TG_TABLE_NAME = 'org_members' AND TG_OP = 'DELETE');
    IF TG_ARGV[0] = 'token' THEN
        SELECT user_id INTO ref FROM api_tokens WHERE id = ref;
    ELSIF TG_ARGV[0] = 'permiso' THEN
        SELECT user_id INTO ref FROM oauth_grants WHERE id = ref;
    END IF;
    IF TG_ARGV[0] IN ('cuenta', 'token', 'permiso') THEN
        IF entera OR EXISTS (SELECT 1 FROM users WHERE id = ref AND kind = 'agent') THEN
            PERFORM jighub_cortar_cuenta(ref);
        END IF;
    ELSIF TG_ARGV[0] = 'equipo' THEN
        INSERT INTO jigd_cortes (equipo, solo_agentes) VALUES (ref, NOT entera);
    ELSIF TG_ARGV[0] = 'organizacion' THEN
        INSERT INTO jigd_cortes (organizacion, solo_agentes) VALUES (ref, NOT entera);
    ELSE
        -- Parar el enjambre no toca la fila del proyecto: se bloquea aquí, para ir antes o después de un canje.
        PERFORM 1 FROM projects WHERE id = ref FOR NO KEY UPDATE;
        INSERT INTO jigd_cortes (jigd) SELECT jigd_project FROM projects WHERE id = ref;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
DROP FUNCTION jighub_cortar_agentes_de(uuid, uuid);
