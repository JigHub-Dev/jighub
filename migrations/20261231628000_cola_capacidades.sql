-- Reparto de la cola según capacidad (docs/diseno/COLA-DE-AGENTES.md): lo que un issue pide saber hacer. Un agente declara al
-- pedir lo que sabe; no le da permisos, solo decide qué issue le toca.
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la nombra.
-- +goose Up
ALTER TABLE issue_queue ADD COLUMN needs text[] NOT NULL DEFAULT '{}' CHECK (cardinality(needs) <= 10);

-- +goose Down
ALTER TABLE issue_queue DROP COLUMN needs;
