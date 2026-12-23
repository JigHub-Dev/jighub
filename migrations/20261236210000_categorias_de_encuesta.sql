-- +goose Up
-- Un formato más para las categorías de discusión: encuesta (cada discusión lleva opciones para votar). Las que ya existen
-- no cambian; la de origen «Encuestas» sigue como estaba y pide opciones por su dirección.
-- jighub:compatible: solo amplía los tipos admitidos; la versión anterior enseña «encuesta» como conversación libre
ALTER TABLE discussion_categories DROP CONSTRAINT discussion_categories_kind_check;
-- jighub:compatible: solo amplía los tipos admitidos
ALTER TABLE discussion_categories ADD CONSTRAINT discussion_categories_kind_check CHECK (kind IN ('general', 'pregunta', 'anuncio', 'encuesta')) NOT VALID;
ALTER TABLE discussion_categories VALIDATE CONSTRAINT discussion_categories_kind_check;

-- +goose Down
UPDATE discussion_categories SET kind = 'general' WHERE kind = 'encuesta';
ALTER TABLE discussion_categories DROP CONSTRAINT discussion_categories_kind_check;
ALTER TABLE discussion_categories ADD CONSTRAINT discussion_categories_kind_check CHECK (kind IN ('general', 'pregunta', 'anuncio'));
