-- +goose Up
-- Variables sin secretos, insignia pública y límite de lo que puede estar en curso, por entorno (docs/diseno/despliegues.md).
-- Todo se añade.
ALTER TABLE environments
    ADD COLUMN variables    jsonb   NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(variables) = 'object' AND octet_length(variables::text) <= 70000),
    ADD COLUMN public_badge boolean NOT NULL DEFAULT false,
    ADD COLUMN run_timeout_minutes integer NOT NULL DEFAULT 0 CHECK (run_timeout_minutes BETWEEN 0 AND 10080);

-- +goose Down
ALTER TABLE environments DROP COLUMN run_timeout_minutes, DROP COLUMN public_badge, DROP COLUMN variables;
