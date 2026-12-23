-- +goose Up
-- Dos credenciales que se quitaban sin cortar lo ya firmado (cortes_de_jigd). El token de un agente de organización vale
-- mientras quien lo respalda pueda administrarlo, y respalda tanto quien emitió su token como quien aprobó su sesión de
-- `jig login` o quien creó su política de CI. Y borrar o apagar una política de CI es revocar una credencial.
-- Las políticas van por organización y quien desactiva una cuenta puede no verlas: la función las mira todas, y solo apunta a
-- quién cortar.
-- jighub:compatible: solo se corta a más; ninguna escritura cambia ni se rechaza.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cortar_cuenta(cuenta uuid) RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    INSERT INTO jigd_cortes (sub) SELECT handle FROM users
     WHERE id = cuenta OR responsible_user_id = cuenta
        OR (responsible_org_id IS NOT NULL AND (id IN (SELECT user_id FROM api_tokens WHERE created_by = cuenta)
            OR id IN (SELECT user_id FROM oauth_grants WHERE approved_by = cuenta)
            OR id IN (SELECT agent_id FROM trust_policies WHERE created_by = cuenta)));
    PERFORM set_config('jighub.bypass', antes, true);
END $$;
-- +goose StatementEnd
CREATE TRIGGER jigd_corte_ci_borrada AFTER DELETE ON trust_policies
    FOR EACH ROW EXECUTE FUNCTION jighub_cortar('cuenta', 'agent_id');
CREATE TRIGGER jigd_corte_ci_apagada AFTER UPDATE OF enabled ON trust_policies
    FOR EACH ROW WHEN (OLD.enabled AND NOT NEW.enabled) EXECUTE FUNCTION jighub_cortar('cuenta', 'agent_id');

-- +goose Down
DROP TRIGGER jigd_corte_ci_apagada ON trust_policies;
DROP TRIGGER jigd_corte_ci_borrada ON trust_policies;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cortar_cuenta(cuenta uuid) RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path FROM CURRENT AS $$
    INSERT INTO jigd_cortes (sub) SELECT handle FROM users
     WHERE id = cuenta OR responsible_user_id = cuenta
        OR (responsible_org_id IS NOT NULL AND id IN (SELECT user_id FROM api_tokens WHERE created_by = cuenta))
$$;
-- +goose StatementEnd
