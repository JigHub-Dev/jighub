-- +goose Up
-- El pedido que nace solo de una conversación también se deshace: su origen es el @N de su primer cambio.
ALTER TABLE request_undos DROP CONSTRAINT request_undos_source_kind_check;
-- jighub:compatible: solo admite un valor más, 'auto'; lo que escribe la versión anterior sigue entrando y la tabla es pequeña
ALTER TABLE request_undos ADD CONSTRAINT request_undos_source_kind_check CHECK (source_kind IN ('issue', 'task', 'redo', 'auto'));

-- +goose Down
DELETE FROM request_undos WHERE source_kind = 'auto';
ALTER TABLE request_undos DROP CONSTRAINT request_undos_source_kind_check;
ALTER TABLE request_undos ADD CONSTRAINT request_undos_source_kind_check CHECK (source_kind IN ('issue', 'task', 'redo'));
