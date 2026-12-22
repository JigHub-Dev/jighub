-- Marcadores protegidos (las «protected tags» de GitHub): patrones de nombre que solo quien mantiene crea, mueve o borra. Van en
-- los ajustes de troncos del proyecto, que ya tienen RLS y su sitio en el inventario.
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la lee ni la escribe.
-- +goose Up
ALTER TABLE trunk_settings ADD COLUMN protected_markers text[] NOT NULL DEFAULT '{}' CHECK (cardinality(protected_markers) <= 20);

-- +goose Down
ALTER TABLE trunk_settings DROP COLUMN protected_markers;
