-- +goose Up
-- Ajustes de la instalación que se cambian desde /admin. Son de la instalación entera: sin organización y sin RLS.
CREATE TABLE instance_settings (
    key        text PRIMARY KEY,
    value      text NOT NULL,
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE instance_settings;
