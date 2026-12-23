-- +goose Up
-- Cuándo vio cada quien una conversación, para enseñar lo nuevo desde su última visita (docs/ISSUES.md). `since` es desde
-- cuándo cuenta lo nuevo en la visita en curso: recargar la página a los pocos minutos no lo borra.
CREATE TABLE conversation_visits (
    user_id      uuid NOT NULL,
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    subject_kind text NOT NULL,
    subject_key  text NOT NULL,
    seen_at      timestamptz NOT NULL DEFAULT now(),
    since        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, project_id, subject_kind, subject_key)
);
SELECT jighub_rls_aplicar('conversation_visits', 'project_id', 'projects', 'estricta');

-- La cuenta borrada no se quita de users: lo que era solo suyo se va con este disparador.
-- +goose StatementBegin
CREATE FUNCTION jighub_visitas_baja() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    DELETE FROM conversation_visits WHERE user_id = NEW.id;
    DELETE FROM conversation_summary_requests WHERE user_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER visitas_al_borrar_la_cuenta AFTER UPDATE OF deleted_at ON users
    FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
    EXECUTE FUNCTION jighub_visitas_baja();

-- +goose Down
DROP TRIGGER visitas_al_borrar_la_cuenta ON users;
DROP FUNCTION jighub_visitas_baja();
SELECT jighub_rls_quitar('conversation_visits');
DROP TABLE conversation_visits;
