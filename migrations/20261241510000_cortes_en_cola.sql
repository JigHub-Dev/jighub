-- +goose Up
-- Cada corte apuntado en jigd_cortes encola además un trabajo, para que un jigd que no contesta se vea en `admin colas`; y la
-- cuarentena de un proyecto encola congelarlo en jig, o descongelarlo al salir (internal/jobs/revocar_jigd.go).
-- jighub:compatible: una columna con valor por defecto, funciones y disparadores; los trabajos van a una cola que el binario
-- anterior no atiende.

-- Quitar UN permiso o UN token suelto de una persona no corta su cuenta entera: sería cortar de más. Lo ya firmado caduca en
-- 5 minutos, y se cortará solo cuando jigd sepa hacerlo por proyecto o por token (J4). Cortan como antes: bloquear o suspender
-- la cuenta, sacarla de una organización, cerrar un proyecto, parar un enjambre, la política de aprobación de la organización
-- y todo lo que se le quite a un agente. `solo_agentes`: el corte de un equipo o una organización deja fuera a las personas.
ALTER TABLE jigd_cortes ADD COLUMN solo_agentes boolean NOT NULL DEFAULT false;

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

-- Uno por transacción (`now()` es su hora). Sin River todavía (una base recién creada) no hay cola ni nada emitido.
-- +goose StatementBegin
CREATE FUNCTION jighub_encolar_cortes() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
    IF to_regclass('river_job') IS NOT NULL THEN
        INSERT INTO river_job (kind, queue, max_attempts, args)
        SELECT 'jigd_revoke', 'cortes', 30, '{}'::jsonb
         WHERE NOT EXISTS (SELECT 1 FROM river_job WHERE kind = 'jigd_revoke' AND state = 'available' AND created_at = now());
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER jigd_cortes_en_cola AFTER INSERT ON jigd_cortes
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_encolar_cortes();

-- +goose StatementBegin
CREATE FUNCTION jighub_cuarentena_jigd() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
    IF to_regclass('river_job') IS NOT NULL THEN
        INSERT INTO river_job (kind, queue, max_attempts, args)
        VALUES ('jigd_quarantine', 'cortes', 300, jsonb_build_object('project_id', NEW.id));
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER jigd_cuarentena AFTER UPDATE OF quarantined_at ON projects
    FOR EACH ROW WHEN ((OLD.quarantined_at IS NULL) <> (NEW.quarantined_at IS NULL))
    EXECUTE FUNCTION jighub_cuarentena_jigd();

-- Los que ya estaban en cuarentena.
-- +goose StatementBegin
DO $$
BEGIN
    IF to_regclass('river_job') IS NOT NULL THEN
        INSERT INTO river_job (kind, queue, max_attempts, args)
        SELECT 'jigd_quarantine', 'cortes', 300, jsonb_build_object('project_id', id) FROM projects WHERE quarantined_at IS NOT NULL;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cortar() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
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
ALTER TABLE jigd_cortes DROP COLUMN solo_agentes;
DROP TRIGGER jigd_cuarentena ON projects;
DROP TRIGGER jigd_cortes_en_cola ON jigd_cortes;
DROP FUNCTION jighub_cuarentena_jigd();
DROP FUNCTION jighub_encolar_cortes();
