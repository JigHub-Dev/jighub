-- +goose Up
-- Al borrar el comentario donde estaba escrito un secreto, se borra lo anotado de él (internal/tokens/hallados.go). Lo que la
-- pasada de fondo aún no miró se marca `gone`: avisa a quien responde por la credencial, queda la línea en la auditoría y
-- después se borra, para que quitar el comentario enseguida no tape que el secreto se publicó.
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la escribe.
ALTER TABLE token_sightings ADD COLUMN gone boolean NOT NULL DEFAULT false;

-- Igual que en 20261241520000; volver a escribirlo en el mismo sitio le quita la marca.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_secreto_a_la_vista() RETURNS trigger LANGUAGE plpgsql AS $$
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
            ON CONFLICT (token_hash, place_kind, place_key, project_id) DO UPDATE SET gone = false WHERE token_sightings.gone;
        END LOOP;
    END LOOP;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- Argumento: la clase de sitio, si la fila no dice la suya en `subject_kind`. Mientras otro texto del mismo sitio siga
-- teniendo el secreto, lo anotado se queda.
-- +goose StatementBegin
CREATE FUNCTION jighub_secreto_borrado() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    fila jsonb := to_jsonb(OLD);
    clase text := COALESCE(fila ->> 'subject_kind', TG_ARGV[0]);
    clave text := COALESCE(fila ->> 'subject_key', '');
    proyecto uuid := (fila ->> 'project_id')::uuid;
    hallado text;
    sigue boolean;
    huellas bytea[];
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.deleted_at IS NOT NULL OR NEW.deleted_at IS NULL THEN
            RETURN NULL;
        END IF;
    END IF;
    FOR hallado IN
        SELECT DISTINCT m[1] FROM regexp_matches(OLD.body, '(jh_(?:pat|agt|oat|ort|scim|ocs|inv)_[0-9A-Za-z]{20,100})', 'g') AS m
    LOOP
        IF TG_TABLE_NAME = 'conv_comments' THEN
            sigue := EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = proyecto AND c.subject_kind = clase
                        AND c.subject_key = clave AND c.deleted_at IS NULL AND strpos(c.body, hallado) > 0)
                OR (clase = 'issue' AND EXISTS (SELECT 1 FROM issues t WHERE t.project_id = proyecto AND t.number::text = clave AND strpos(t.title, hallado) > 0))
                OR (clase = 'proposal' AND EXISTS (SELECT 1 FROM proposals t WHERE t.project_id = proyecto AND t.number::text = clave AND strpos(t.title, hallado) > 0))
                OR (clase = 'discussion' AND EXISTS (SELECT 1 FROM discussions t WHERE t.project_id = proyecto AND t.number::text = clave AND strpos(t.title, hallado) > 0));
        ELSIF TG_TABLE_NAME = 'snippet_comments' THEN
            sigue := EXISTS (SELECT 1 FROM snippet_comments c WHERE c.deleted_at IS NULL AND strpos(c.body, hallado) > 0);
        ELSE
            sigue := EXISTS (SELECT 1 FROM security_report_messages c WHERE c.project_id = proyecto AND strpos(c.body, hallado) > 0);
        END IF;
        CONTINUE WHEN sigue;
        huellas := ARRAY[sha256(convert_to(hallado, 'UTF8')), sha256(convert_to('proyecto:' || hallado, 'UTF8'))];
        DELETE FROM token_sightings WHERE token_hash = ANY(huellas) AND place_kind = clase AND place_key = clave
            AND project_id IS NOT DISTINCT FROM proyecto AND noticed_at IS NOT NULL;
        UPDATE token_sightings SET gone = true WHERE token_hash = ANY(huellas) AND place_kind = clase AND place_key = clave
            AND project_id IS NOT DISTINCT FROM proyecto AND noticed_at IS NULL;
    END LOOP;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo borra lo anotado; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_borrado AFTER DELETE OR UPDATE OF deleted_at ON conv_comments FOR EACH ROW
    WHEN (strpos(OLD.body, 'jh_') > 0) EXECUTE FUNCTION jighub_secreto_borrado('conversacion');
-- jighub:compatible: solo borra lo anotado; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_borrado AFTER DELETE OR UPDATE OF deleted_at ON snippet_comments FOR EACH ROW
    WHEN (strpos(OLD.body, 'jh_') > 0) EXECUTE FUNCTION jighub_secreto_borrado('snippet');
-- jighub:compatible: solo borra lo anotado; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_borrado AFTER DELETE ON security_report_messages FOR EACH ROW
    WHEN (strpos(OLD.body, 'jh_') > 0) EXECUTE FUNCTION jighub_secreto_borrado('security');

-- Recuperar un comentario borrado vuelve a anotar lo que dice.
-- jighub:compatible: solo anota; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_recuperado AFTER UPDATE OF deleted_at ON conv_comments FOR EACH ROW
    WHEN (OLD.deleted_at IS NOT NULL AND NEW.deleted_at IS NULL AND strpos(NEW.body, 'jh_') > 0)
    EXECUTE FUNCTION jighub_secreto_a_la_vista('body', 'conversacion');
-- jighub:compatible: solo anota; la versión anterior escribe igual.
CREATE TRIGGER z_secreto_recuperado AFTER UPDATE OF deleted_at ON snippet_comments FOR EACH ROW
    WHEN (OLD.deleted_at IS NOT NULL AND NEW.deleted_at IS NULL AND strpos(NEW.body, 'jh_') > 0)
    EXECUTE FUNCTION jighub_secreto_a_la_vista('body', 'snippet');

-- +goose Down
DROP TRIGGER z_secreto_recuperado ON snippet_comments;
DROP TRIGGER z_secreto_recuperado ON conv_comments;
DROP TRIGGER z_secreto_borrado ON security_report_messages;
DROP TRIGGER z_secreto_borrado ON snippet_comments;
DROP TRIGGER z_secreto_borrado ON conv_comments;
DROP FUNCTION jighub_secreto_borrado();
ALTER TABLE token_sightings DROP COLUMN gone;
