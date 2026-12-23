-- +goose Up
-- jighub:compatible: tabla nueva y columnas con valor por defecto; el binario anterior no las lee ni las escribe.
-- Apartar una tarea para empezar («me encargo», internal/community/apartar.go). Apagado de origen: un proyecto que ya existe
-- queda como estaba hasta que quien lo mantiene lo enciende.
SELECT set_config('jighub.bypass', 'on', true);

ALTER TABLE project_interaction
    ADD COLUMN claims_enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN claims_days    integer NOT NULL DEFAULT 7 CHECK (claims_days BETWEEN 1 AND 60),
    ADD COLUMN claims_max     integer NOT NULL DEFAULT 2 CHECK (claims_max BETWEEN 1 AND 20);

-- Una fila por issue. La caducidad no se barre: se calcula al leer con la fecha y los comentarios.
CREATE TABLE issue_claims (
    issue_id   uuid PRIMARY KEY REFERENCES issues (id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE, -- la cuenta que la apartó (persona o agente)
    owner_id   uuid NOT NULL,                                         -- quien responde (persona u organización): para el tope
    claimed_at timestamptz NOT NULL DEFAULT now(),
    removed_at timestamptz                                            -- la quitó quien mantiene
);
CREATE INDEX issue_claims_project_idx ON issue_claims (project_id);
CREATE INDEX issue_claims_owner_idx ON issue_claims (owner_id);
CREATE INDEX issue_claims_user_idx ON issue_claims (user_id);
SELECT jighub_rls_aplicar('issue_claims', 'project_id', 'projects', 'estricta');

-- La fila de una cuenta borrada no se borra: sus tareas apartadas se quitan al marcarla.
-- +goose StatementBegin
CREATE FUNCTION jighub_apartadas_baja() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM issue_claims WHERE user_id = NEW.id OR owner_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: el disparador solo toca la tabla nueva.
CREATE TRIGGER jighub_apartadas_baja AFTER UPDATE OF deleted_at ON users FOR EACH ROW
    WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
    EXECUTE FUNCTION jighub_apartadas_baja();

-- +goose Down
SELECT set_config('jighub.bypass', 'on', true);
DROP TRIGGER jighub_apartadas_baja ON users;
DROP FUNCTION jighub_apartadas_baja();
SELECT jighub_rls_quitar('issue_claims');
DROP TABLE issue_claims;
ALTER TABLE project_interaction
    DROP COLUMN claims_enabled,
    DROP COLUMN claims_days,
    DROP COLUMN claims_max;
