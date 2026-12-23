-- +goose Up
-- Secretos de jighub vistos escritos en jighub (internal/tokens/hallados.go). Nunca se guarda el secreto: su huella (SHA-256, la
-- misma con la que está guardada la credencial), su prefijo público y dónde se vio. Sin `noticed_at`: por mirar; la pasada de
-- fondo borra las que no son de ninguna credencial que valga y avisa de las demás.
-- jighub:compatible: tabla, función y disparadores nuevos; el binario anterior no lee la tabla.
CREATE TABLE token_sightings (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash bytea NOT NULL,
    prefix     text NOT NULL,
    place_kind text NOT NULL,
    place_key  text NOT NULL DEFAULT '',
    project_id uuid REFERENCES projects (id) ON DELETE CASCADE,
    found_at   timestamptz NOT NULL DEFAULT now(),
    noticed_at timestamptz,
    UNIQUE NULLS NOT DISTINCT (token_hash, place_kind, place_key, project_id)
);
CREATE INDEX token_sightings_pending ON token_sightings (found_at, id) WHERE noticed_at IS NULL;

-- Argumentos: la columna con el texto y la clase de sitio (si la fila no dice la suya en `subject_kind`).
-- +goose StatementBegin
CREATE FUNCTION jighub_secreto_a_la_vista() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    fila jsonb := to_jsonb(NEW);
    hallado text;
    previo text;
BEGIN
    FOR hallado IN
        SELECT DISTINCT m[1] FROM regexp_matches(fila ->> TG_ARGV[0], '(jh_(?:pat|agt|oat|ort|scim|ocs|inv)_[0-9A-Za-z]{20,100})', 'g') AS m LIMIT 20
    LOOP
        -- Un enlace de invitación a un proyecto se guarda resumido con otro dominio (accounts.LinkHashes).
        FOREACH previo IN ARRAY CASE WHEN starts_with(hallado, 'jh_inv_') THEN ARRAY['', 'proyecto:'] ELSE ARRAY[''] END LOOP
            INSERT INTO token_sightings (token_hash, prefix, place_kind, place_key, project_id)
            VALUES (sha256(convert_to(previo || hallado, 'UTF8')), substring(hallado FROM '^jh_[a-z]+_'),
                    COALESCE(fila ->> 'subject_kind', TG_ARGV[1]), COALESCE(fila ->> 'subject_key', fila ->> 'number', ''),
                    (fila ->> 'project_id')::uuid)
            ON CONFLICT DO NOTHING;
        END LOOP;
    END LOOP;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo anota; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_a_la_vista AFTER INSERT OR UPDATE OF body ON conv_comments FOR EACH ROW
    WHEN (strpos(NEW.body, 'jh_') > 0) EXECUTE FUNCTION jighub_secreto_a_la_vista('body', 'conversacion');
-- jighub:compatible: solo anota; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_a_la_vista AFTER INSERT OR UPDATE OF title ON issues FOR EACH ROW
    WHEN (strpos(NEW.title, 'jh_') > 0) EXECUTE FUNCTION jighub_secreto_a_la_vista('title', 'issue');
-- jighub:compatible: solo anota; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_a_la_vista AFTER INSERT OR UPDATE OF title ON proposals FOR EACH ROW
    WHEN (strpos(NEW.title, 'jh_') > 0) EXECUTE FUNCTION jighub_secreto_a_la_vista('title', 'proposal');
-- jighub:compatible: solo anota; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_a_la_vista AFTER INSERT OR UPDATE OF title ON discussions FOR EACH ROW
    WHEN (strpos(NEW.title, 'jh_') > 0) EXECUTE FUNCTION jighub_secreto_a_la_vista('title', 'discussion');
-- jighub:compatible: solo anota; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_a_la_vista AFTER INSERT OR UPDATE OF body ON security_report_messages FOR EACH ROW
    WHEN (strpos(NEW.body, 'jh_') > 0) EXECUTE FUNCTION jighub_secreto_a_la_vista('body', 'security');
-- jighub:compatible: solo anota; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_a_la_vista AFTER INSERT OR UPDATE OF body ON snippet_comments FOR EACH ROW
    WHEN (strpos(NEW.body, 'jh_') > 0) EXECUTE FUNCTION jighub_secreto_a_la_vista('body', 'snippet');

-- +goose Down
DROP TRIGGER z_secreto_a_la_vista ON snippet_comments;
DROP TRIGGER z_secreto_a_la_vista ON security_report_messages;
DROP TRIGGER z_secreto_a_la_vista ON discussions;
DROP TRIGGER z_secreto_a_la_vista ON proposals;
DROP TRIGGER z_secreto_a_la_vista ON issues;
DROP TRIGGER z_secreto_a_la_vista ON conv_comments;
DROP FUNCTION jighub_secreto_a_la_vista();
DROP TABLE token_sightings;
