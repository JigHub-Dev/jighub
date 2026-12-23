-- +goose Up
-- jighub:compatible: una columna que puede quedar vacía; la versión anterior no la lee ni la escribe.
-- Un issue que entra por una importación con la fecha límite ya encima no avisa por ella: aquí queda la fecha de la que no
-- hay que avisar. Cambiar la fecha vuelve a avisar.
ALTER TABLE issues ADD COLUMN due_quiet date;

-- +goose Down
ALTER TABLE issues DROP COLUMN due_quiet;
