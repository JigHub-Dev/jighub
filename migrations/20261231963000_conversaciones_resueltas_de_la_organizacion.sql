-- «Exigir conversaciones resueltas» para todos los proyectos de una organización (docs/diseno/reglas-de-organizacion.md).
-- +goose Up
-- jighub:compatible: columna con valor por omisión que la versión anterior no usa; con ella la regla deja de aplicarse.
ALTER TABLE org_rules
    ADD COLUMN require_resolved boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE org_rules
    DROP COLUMN require_resolved;
