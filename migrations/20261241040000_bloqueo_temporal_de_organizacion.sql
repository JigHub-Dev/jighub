-- +goose Up
-- El bloqueo de una organización puede ponerse por un tiempo. NULL: sin fin, como hasta ahora. Lo que vence lo borra la
-- tarea de lo que caduca, igual que si alguien lo hubiera quitado.
-- jighub:compatible: columna nueva que admite NULL; la versión anterior no la lee ni la escribe, y para ella el bloqueo
-- sigue puesto hasta que se quite.
ALTER TABLE org_blocks ADD COLUMN expires_at timestamptz;

-- +goose Down
ALTER TABLE org_blocks DROP COLUMN expires_at;
