-- +goose Up
-- Cuántas peticiones hizo cada token o aplicación, por día y patrón de ruta (docs/diseno/uso-de-la-api.md). Solo una tabla
-- nueva: la versión anterior no la conoce. subject_id es api_tokens.id o oauth_apps.id según kind, sin clave foránea: lo que
-- quede de un token o una aplicación borrados no se enseña y lo purga la retención.
CREATE TABLE api_usage (
    day        date   NOT NULL,
    kind       text   NOT NULL CHECK (kind IN ('token', 'app')),
    subject_id uuid   NOT NULL,
    user_id    uuid   NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    route      text   NOT NULL,
    requests   bigint NOT NULL,
    errors     bigint NOT NULL,
    limited    bigint NOT NULL,
    org_id     uuid,
    PRIMARY KEY (kind, subject_id, user_id, day, route)
);
CREATE INDEX api_usage_user_idx ON api_usage (user_id, day);
CREATE INDEX api_usage_day_idx ON api_usage (day);
-- org_id: la organización que responde por el agente o la dueña de la aplicación; nulo (visible en cualquier contexto) en lo
-- personal. Lo escribe quien inserta.
SELECT jighub_rls_aplicar('api_usage', NULL, NULL, 'compartida');

-- +goose Down
DROP TABLE api_usage;
