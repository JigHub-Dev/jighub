-- Referencias automáticas de una organización (docs/diseno/referencias-automaticas.md): valen en todos sus proyectos; la de un
-- proyecto con el mismo prefijo gana. Las definen los dueños. Se leen uniendo con el `org_id` actual del proyecto: al
-- traspasarlo dejan de aplicar solas.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE org_autolinks (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    prefix       text NOT NULL CHECK (char_length(prefix) BETWEEN 2 AND 20),
    url_template text NOT NULL CHECK (char_length(url_template) <= 500 AND url_template ~ '^https?://' AND strpos(url_template, '<num>') > 0),
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (org_id, prefix)
);
SELECT jighub_rls_aplicar('org_autolinks', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('org_autolinks');
DROP TABLE org_autolinks;
