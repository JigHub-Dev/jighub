-- Se quitan los fragmentos. Si alguna de sus tablas tiene filas, la migración se para sin tocar nada.
-- +goose Up
-- Sin FORCE el dueño de las tablas ve todas las filas: con él, contar daría cero aunque las hubiera. Todo va en la misma
-- transacción, así que si se para la protección vuelve.
ALTER TABLE snippets NO FORCE ROW LEVEL SECURITY;
ALTER TABLE snippet_versions NO FORCE ROW LEVEL SECURITY;
ALTER TABLE snippet_comments NO FORCE ROW LEVEL SECURITY;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM snippets) OR EXISTS (SELECT 1 FROM snippet_versions) OR EXISTS (SELECT 1 FROM snippet_comments) THEN
        RAISE EXCEPTION 'hay fragmentos guardados y esta versión los quita: guárdalos con la versión anterior y bórralos antes de actualizar';
    END IF;
END $$;
-- +goose StatementEnd
-- jighub:corte: la versión anterior lee y escribe estas tablas; están vacías, así que no se pierde nada.
DROP TABLE snippet_comments;
-- jighub:corte: la versión anterior lee y escribe estas tablas; están vacías.
DROP TABLE snippet_versions;
-- jighub:corte: la versión anterior lee y escribe estas tablas; están vacías.
DROP TABLE snippets;
-- jighub:corte: solo la usaban los disparadores de esas tablas.
DROP FUNCTION jighub_tope_instalacion_fragmentos();
-- jighub:corte: solo la usaban los disparadores de esas tablas.
DROP FUNCTION jighub_retirada_de_fragmento();
-- jighub:corte: solo la usaban los disparadores de esas tablas.
DROP FUNCTION jighub_retirada_de_comentario_de_fragmento();

-- +goose Down
-- No se vuelve atrás: las tablas no se recrean.
SELECT 1;
