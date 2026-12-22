-- +goose Up
-- Quién dio a una cuenta una credencial (token, `jig login` o política de CI), y entre qué momentos. Antes se calculaba de las
-- propias filas de la credencial: borrar la política o confirmarla (que cambia created_by) devolvía el voto a quien la lanzó.
-- Aquí solo se añade y se cierra: nada se borra ni cambia de dueño. La llenan disparadores, así ningún camino se la salta. Sin
-- claves foráneas: tiene que sobrevivir a lo que anota.
CREATE TABLE agent_backings (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    source     uuid NOT NULL, -- el token, la autorización o la política
    agent_id   uuid NOT NULL,
    backer_id  uuid NOT NULL,
    started_at timestamptz NOT NULL,
    ended_at   timestamptz -- nulo: viva y sin fecha de fin
);
CREATE INDEX agent_backings_agent_idx ON agent_backings (agent_id);
CREATE INDEX agent_backings_source_idx ON agent_backings (source);

-- +goose StatementBegin
CREATE FUNCTION jighub_backing() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    o          jsonb;
    n          jsonb;
    old_backer uuid;
    new_backer uuid;
    old_end    timestamptz;
    new_end    timestamptz;
BEGIN
    -- TG_ARGV: columna de la cuenta que recibe la credencial y columna de quien la da.
    IF TG_OP <> 'INSERT' THEN
        o := to_jsonb(OLD);
        old_backer := o ->> TG_ARGV[1];
        old_end := LEAST((o ->> 'expires_at')::timestamptz, (o ->> 'revoked_at')::timestamptz);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        n := to_jsonb(NEW);
        new_backer := n ->> TG_ARGV[1];
        new_end := LEAST((n ->> 'expires_at')::timestamptz, (n ->> 'revoked_at')::timestamptz);
    END IF;

    IF TG_OP = 'DELETE' OR (TG_OP = 'UPDATE' AND old_backer IS DISTINCT FROM new_backer) THEN
        UPDATE agent_backings SET ended_at = LEAST(ended_at, now()) WHERE source = (o ->> 'id')::uuid;
    ELSIF TG_OP = 'UPDATE' AND old_end IS DISTINCT FROM new_end THEN
        -- Renovar algo ya caducado abre otro tramo: el hueco no se rellena.
        IF old_end IS NULL OR old_end > now() THEN
            UPDATE agent_backings SET ended_at = new_end
            WHERE source = (n ->> 'id')::uuid AND backer_id = new_backer AND ended_at IS NOT DISTINCT FROM old_end;
            RETURN NULL;
        END IF;
    ELSIF TG_OP = 'UPDATE' THEN
        RETURN NULL;
    END IF;

    IF new_backer IS NOT NULL THEN
        INSERT INTO agent_backings (source, agent_id, backer_id, started_at, ended_at)
        VALUES ((n ->> 'id')::uuid, (n ->> TG_ARGV[0])::uuid, new_backer,
                CASE WHEN TG_OP = 'INSERT' THEN (n ->> 'created_at')::timestamptz ELSE now() END, new_end);
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER api_tokens_backing AFTER INSERT OR UPDATE OR DELETE ON api_tokens
    FOR EACH ROW EXECUTE FUNCTION jighub_backing('user_id', 'created_by');
CREATE TRIGGER oauth_grants_backing AFTER INSERT OR UPDATE OR DELETE ON oauth_grants
    FOR EACH ROW EXECUTE FUNCTION jighub_backing('user_id', 'approved_by');
CREATE TRIGGER trust_policies_backing AFTER INSERT OR UPDATE OR DELETE ON trust_policies
    FOR EACH ROW EXECUTE FUNCTION jighub_backing('agent_id', 'created_by');

-- Lo que hoy existe. Lo ya borrado o reescrito no se puede recuperar.
INSERT INTO agent_backings (source, agent_id, backer_id, started_at, ended_at)
SELECT id, user_id, created_by, created_at, LEAST(expires_at, revoked_at) FROM api_tokens WHERE created_by IS NOT NULL
UNION ALL
SELECT id, user_id, approved_by, created_at, revoked_at FROM oauth_grants WHERE approved_by IS NOT NULL
UNION ALL
SELECT id, agent_id, created_by, created_at, expires_at FROM trust_policies WHERE created_by IS NOT NULL;

-- +goose Down
DROP TRIGGER api_tokens_backing ON api_tokens;
DROP TRIGGER oauth_grants_backing ON oauth_grants;
DROP TRIGGER trust_policies_backing ON trust_policies;
DROP FUNCTION jighub_backing();
DROP TABLE agent_backings;
