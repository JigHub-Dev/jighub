-- +goose Up
-- El texto (conversación e incidentes) cuenta en el espacio del dueño. El reparto marca aquí los proyectos de un dueño que
-- llegó a su tope, para no sumar el espacio en cada comentario.
ALTER TABLE project_storage ADD COLUMN owner_full boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE project_storage DROP COLUMN owner_full;
