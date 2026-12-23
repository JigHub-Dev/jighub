-- +goose Up
-- Resumen de una conversación hecho por el agente de quien lo pide (docs/ISSUES.md, «Resumen de la conversación»). Uno por
-- conversación; rehacerlo lo sustituye. Si algo de lo que resume se borra, se oculta o se elimina, el texto se quita.
CREATE TABLE conversation_summaries (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id     uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    subject_kind   text NOT NULL,
    subject_key    text NOT NULL,
    agent_id       uuid NOT NULL, -- sin clave ajena: el nombre se lee de la cuenta, que no se borra
    responsible_id uuid,
    body           text NOT NULL CHECK (char_length(body) <= 8000),
    upto_at        timestamptz NOT NULL, -- la fecha del último comentario que leyó
    created_at     timestamptz NOT NULL DEFAULT now(),
    withdrawn_at   timestamptz,
    UNIQUE (project_id, subject_kind, subject_key)
);
SELECT jighub_rls_aplicar('conversation_summaries', 'project_id', 'projects', 'estricta');

-- Quién pidió un resumen y espera a su agente.
CREATE TABLE conversation_summary_requests (
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    subject_kind text NOT NULL,
    subject_key  text NOT NULL,
    user_id      uuid NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, subject_kind, subject_key, user_id)
);
CREATE INDEX conversation_summary_requests_user_idx ON conversation_summary_requests (user_id, created_at);
SELECT jighub_rls_aplicar('conversation_summary_requests', 'project_id', 'projects', 'estricta');

-- +goose StatementBegin
CREATE FUNCTION jighub_resumen_retirar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    c conv_comments%ROWTYPE;
BEGIN
    IF TG_TABLE_NAME = 'conv_comments' THEN
        c := OLD;
    ELSE
        SELECT * INTO c FROM conv_comments WHERE id = NEW.comment_id;
    END IF;
    -- Lo que no es un comentario (la descripción) entra en todo resumen.
    UPDATE conversation_summaries SET body = '', withdrawn_at = now()
    WHERE project_id = c.project_id AND subject_kind = c.subject_kind AND subject_key = c.subject_key
      AND withdrawn_at IS NULL AND (c.role <> 'comment' OR c.created_at <= upto_at);
    RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER resumen_al_borrar AFTER UPDATE OF deleted_at, purged_at, project_id, subject_kind, subject_key ON conv_comments
    FOR EACH ROW WHEN ((OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL) OR (OLD.purged_at IS NULL AND NEW.purged_at IS NOT NULL)
        OR OLD.project_id IS DISTINCT FROM NEW.project_id OR OLD.subject_kind IS DISTINCT FROM NEW.subject_kind
        OR OLD.subject_key IS DISTINCT FROM NEW.subject_key)
    EXECUTE FUNCTION jighub_resumen_retirar();
CREATE TRIGGER resumen_al_eliminar_version AFTER UPDATE OF purged_at ON conv_revisions
    FOR EACH ROW WHEN (OLD.purged_at IS NULL AND NEW.purged_at IS NOT NULL)
    EXECUTE FUNCTION jighub_resumen_retirar();
CREATE TRIGGER resumen_al_ocultar AFTER INSERT ON conv_moderation
    FOR EACH ROW WHEN (NEW.kind = 'hidden')
    EXECUTE FUNCTION jighub_resumen_retirar();

-- +goose Down
DROP TRIGGER resumen_al_ocultar ON conv_moderation;
DROP TRIGGER resumen_al_eliminar_version ON conv_revisions;
DROP TRIGGER resumen_al_borrar ON conv_comments;
DROP FUNCTION jighub_resumen_retirar();
SELECT jighub_rls_quitar('conversation_summary_requests');
SELECT jighub_rls_quitar('conversation_summaries');
DROP TABLE conversation_summary_requests;
DROP TABLE conversation_summaries;
