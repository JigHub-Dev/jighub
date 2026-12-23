-- +goose Up
-- Propuestas encadenadas: below_number es la propuesta del mismo proyecto sobre la que está hecha esta, y below_rev la versión de
-- aquella contra la que se calculó la actual. Los números crecen y la de abajo existe antes: con below_number < number no hay
-- ciclos. La versión anterior no nombra las columnas y sigue insertando con nulo.
ALTER TABLE proposals ADD COLUMN below_number integer, ADD COLUMN below_rev integer;
-- jighub:compatible: la versión anterior no nombra las columnas: inserta con nulos, que la restricción admite. NOT VALID; se valida aparte.
ALTER TABLE proposals ADD CONSTRAINT proposals_cadena
    CHECK ((below_number IS NULL AND below_rev IS NULL) OR (below_number > 0 AND below_number < number AND below_rev > 0)) NOT VALID;

-- +goose Down
ALTER TABLE proposals DROP CONSTRAINT IF EXISTS proposals_cadena;
ALTER TABLE proposals DROP COLUMN IF EXISTS below_rev, DROP COLUMN IF EXISTS below_number;
