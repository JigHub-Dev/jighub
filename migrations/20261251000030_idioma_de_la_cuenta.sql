-- +goose Up
-- El idioma que la persona eligió para la web y el correo. Vacío: no ha elegido y manda el de su navegador.
ALTER TABLE users ADD COLUMN language text NOT NULL DEFAULT '' CHECK (language IN ('', 'en', 'es'));

-- +goose Down
ALTER TABLE users DROP COLUMN language;
