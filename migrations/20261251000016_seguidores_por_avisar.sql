-- +goose Up
-- jighub:compatible: columna nueva que puede estar vacía; la versión anterior no la nombra.
-- Mientras quedan seguidores por avisar de un comentario, hasta quién se llegó; NULL: no queda nadie.
ALTER TABLE conv_comments ADD COLUMN follow_after uuid;

-- +goose Down
ALTER TABLE conv_comments DROP COLUMN follow_after;
