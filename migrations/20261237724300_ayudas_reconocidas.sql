-- +goose Up
-- Ayuda que no deja commits (responder, revisar, documentar, probar, traducir, diseñar), anotada a mano por quien mantiene
-- (internal/community/reconocidas.go). Solo se añade.
CREATE TABLE help_credits (
    project_id  uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind        text        NOT NULL CHECK (kind IN ('responder', 'revisar', 'documentar', 'probar', 'traducir', 'disenar')),
    recorded_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    declined_at timestamptz, -- la cuenta se quitó: no sale y no se la vuelve a anotar en el proyecto hasta que ella quiera
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_id, kind)
);
CREATE INDEX help_credits_user_idx ON help_credits (user_id);
SELECT jighub_rls_aplicar('help_credits', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE help_credits;
