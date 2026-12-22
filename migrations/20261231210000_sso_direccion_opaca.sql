-- +goose Up
-- Las rutas de inicio de sesión único llevan un identificador opaco en vez del nombre corto: quien llega sin haber entrado ve
-- la dirección del proveedor (con el retorno de jighub dentro) y esta no puede decir de qué organización es. La clave de la
-- dirección de entrada se deriva del número de generación: rotarla es subirlo (docs/DECISIONES.md, 2026-12-21).
ALTER TABLE organizations ADD COLUMN sso_ref text NOT NULL DEFAULT replace(gen_random_uuid()::text, '-', '');
ALTER TABLE organizations ADD CONSTRAINT organizations_sso_ref_key UNIQUE (sso_ref);
ALTER TABLE organizations ADD COLUMN sso_key_gen integer NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE organizations DROP COLUMN sso_key_gen;
ALTER TABLE organizations DROP COLUMN sso_ref;
