-- +goose Up
-- Regla de organización «solo miembros con correo de un dominio verificado». La hace cumplir la base en toda alta de
-- miembro (invitación, enlace, directorio, inicio de sesión único y alta a mano). Apagada por omisión y no saca a nadie.
ALTER TABLE org_rules ADD COLUMN member_domain_only boolean NOT NULL DEFAULT false;

-- ¿Puede la cuenta ser miembro con la regla puesta? Cuenta un correo demostrado de un dominio verificado de esa
-- organización: el propio de la cuenta, el de GitHub o Google, el de su inicio de sesión único (no el de otra) o el que
-- puso su directorio. A un agente se le mira quien responde por él; los de una organización y la administración de la
-- instalación pasan.
-- +goose StatementBegin
CREATE FUNCTION jighub_cumple_dominio(en uuid, cuenta uuid) RETURNS boolean LANGUAGE sql STABLE SET search_path FROM CURRENT AS $$
    WITH quien AS (
        SELECT CASE WHEN u.kind = 'agent' THEN u.responsible_user_id ELSE u.id END AS persona FROM users u WHERE u.id = cuenta
    ), dominios AS (
        SELECT d.domain FROM org_domains d WHERE d.org_id = en AND d.verified_at IS NOT NULL
    )
    SELECT EXISTS (
        SELECT 1 FROM quien q
         WHERE q.persona IS NULL
            OR EXISTS (SELECT 1 FROM users p WHERE p.id = q.persona AND p.is_instance_admin)
            OR (q.persona <> cuenta AND EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = en AND m.user_id = q.persona))
            OR EXISTS (SELECT 1 FROM account_emails a
                        WHERE a.user_id = q.persona AND split_part(a.email, '@', 2) IN (SELECT domain FROM dominios))
            OR EXISTS (SELECT 1 FROM identities i
                        WHERE i.user_id = q.persona AND i.email_verified AND split_part(lower(i.email), '@', 2) IN (SELECT domain FROM dominios)
                          AND (i.provider NOT LIKE 'sso:%'
                               OR EXISTS (SELECT 1 FROM sso_connections c WHERE c.org_id = en AND i.provider = 'sso:' || c.id::text)))
            OR EXISTS (SELECT 1 FROM scim_resources r JOIN users p ON p.id = r.user_id
                        WHERE r.org_id = en AND r.kind = 'user' AND r.user_id = q.persona
                          AND (split_part(lower(r.user_name), '@', 2) IN (SELECT domain FROM dominios)
                               OR (r.scim_created AND split_part(lower(p.email), '@', 2) IN (SELECT domain FROM dominios))))
    )
$$;
-- +goose StatementEnd

-- Se comprueba al confirmar la transacción: el alta puede guardar el correo o la ficha del directorio después de la fila de
-- miembro. Quien la sumó la administración de la instalación queda fuera de la regla.
-- +goose StatementBegin
CREATE FUNCTION jighub_solo_dominio() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM org_rules o WHERE o.org_id = NEW.org_id AND o.member_domain_only)
       AND EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = NEW.org_id AND m.user_id = NEW.user_id AND NOT m.added_by_admin)
       AND NOT jighub_cumple_dominio(NEW.org_id, NEW.user_id) THEN
        RAISE EXCEPTION 'jighub: la cuenta no tiene correo de un dominio verificado de la organización'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'jighub_dominio_de_miembro';
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd

-- jighub:compatible: con la regla apagada, que es como nace, no rechaza nada
CREATE CONSTRAINT TRIGGER jighub_dominio AFTER INSERT ON org_members DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION jighub_solo_dominio();

-- +goose Down
DROP TRIGGER jighub_dominio ON org_members;
DROP FUNCTION jighub_solo_dominio();
DROP FUNCTION jighub_cumple_dominio(uuid, uuid);
ALTER TABLE org_rules DROP COLUMN member_domain_only;
