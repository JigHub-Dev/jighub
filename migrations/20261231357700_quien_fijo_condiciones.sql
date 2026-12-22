-- +goose Up
-- Confirmar una política de CI pasa a otra persona la respuesta por ella, pero las condiciones (qué CI entra como el agente) las
-- fijó quien la creó y no cambian: su tramo en agent_backings sigue lo que dure la política, o aprobaría lo que entra de su CI.
-- Quien las fijó es la primera anotación de la política. Va después de trust_policies_backing (los disparadores corren por
-- orden de nombre), que acaba de cerrar ese tramo.
-- +goose StatementBegin
CREATE FUNCTION jighub_backing_condiciones() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    author uuid;
BEGIN
    IF NEW.created_by IS NULL THEN
        RETURN NULL; -- sin responsable no entra nada
    END IF;
    SELECT backer_id INTO author FROM agent_backings WHERE source = NEW.id ORDER BY id LIMIT 1;
    IF author IS NULL OR author = NEW.created_by THEN
        RETURN NULL;
    END IF;
    UPDATE agent_backings SET ended_at = NEW.expires_at
    WHERE source = NEW.id AND backer_id = author AND (ended_at IS NULL OR ended_at >= now());
    -- Renovar una caducada abre otro tramo: el hueco no se rellena.
    IF NOT FOUND AND NEW.expires_at > now() THEN
        INSERT INTO agent_backings (source, agent_id, backer_id, started_at, ended_at)
        VALUES (NEW.id, NEW.agent_id, author, now(), NEW.expires_at);
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER trust_policies_condiciones AFTER UPDATE ON trust_policies
    FOR EACH ROW EXECUTE FUNCTION jighub_backing_condiciones();

-- Las ya confirmadas por otra persona y aún vigentes.
UPDATE agent_backings b SET ended_at = p.expires_at
FROM trust_policies p
WHERE b.source = p.id AND p.expires_at > now() AND p.created_by IS NOT NULL
  AND b.id = (SELECT min(x.id) FROM agent_backings x WHERE x.source = p.id)
  AND b.ended_at < p.expires_at;

-- +goose Down
DROP TRIGGER trust_policies_condiciones ON trust_policies;
DROP FUNCTION jighub_backing_condiciones();
