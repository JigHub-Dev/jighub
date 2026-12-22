-- +goose Up
-- Quien no administra la instalación no se queda con lo que emitió para otras personas mientras sí lo era (tiene el secreto):
-- tokens y sesiones de máquina de sus agentes personales, y tokens de sus propias cuentas. Lo de agentes de organización lo
-- cubre jighub_dejar_administracion, que respeta a quien sigue siendo dueña o mantenedora.
-- +goose StatementBegin
CREATE FUNCTION jighub_revocar_emitidos_para_otros(quien uuid) RETURNS void LANGUAGE plpgsql AS $$
DECLARE antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true);
    UPDATE api_tokens t SET revoked_at = now() FROM users a
        WHERE t.user_id = a.id AND t.created_by = quien AND t.revoked_at IS NULL AND a.id <> quien
        AND a.responsible_org_id IS NULL AND a.responsible_user_id IS DISTINCT FROM quien;
    UPDATE oauth_grants g SET revoked_at = now(), revoked_reason = 'quien la aprobó dejó la administración' FROM users a
        WHERE g.user_id = a.id AND g.approved_by = quien AND g.revoked_at IS NULL AND a.id <> quien
        AND a.responsible_org_id IS NULL AND a.responsible_user_id IS DISTINCT FROM quien;
    PERFORM set_config('jighub.bypass', antes, true);
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_dejar_administracion_ajenos() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM jighub_revocar_emitidos_para_otros(NEW.id);
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER users_dejar_administracion_ajenos AFTER UPDATE OF is_instance_admin ON users
    FOR EACH ROW WHEN (OLD.is_instance_admin AND NOT NEW.is_instance_admin) EXECUTE FUNCTION jighub_dejar_administracion_ajenos();

-- Lo que ya quedó así: solo quien administra emite para otra persona, así que si hoy no administra, sobra.
SELECT jighub_revocar_emitidos_para_otros(u.id) FROM users u
WHERE u.kind = 'person' AND NOT u.is_instance_admin
  AND (EXISTS (SELECT 1 FROM api_tokens t WHERE t.created_by = u.id AND t.user_id <> u.id AND t.revoked_at IS NULL)
    OR EXISTS (SELECT 1 FROM oauth_grants g WHERE g.approved_by = u.id AND g.user_id <> u.id AND g.revoked_at IS NULL));

-- +goose Down
DROP TRIGGER users_dejar_administracion_ajenos ON users;
DROP FUNCTION jighub_dejar_administracion_ajenos();
DROP FUNCTION jighub_revocar_emitidos_para_otros(uuid);
