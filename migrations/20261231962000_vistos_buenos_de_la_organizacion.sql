-- Vistos buenos que una organización pide en todos sus proyectos (docs/diseno/reglas-de-organizacion.md). 0 es que no pide.
-- +goose Up
-- jighub:compatible: columnas con valor por omisión que la versión anterior no usa; con ella la regla deja de aplicarse.
ALTER TABLE org_rules
    ADD COLUMN min_approvals integer NOT NULL DEFAULT 0 CHECK (min_approvals BETWEEN 0 AND 6),
    ADD COLUMN dismiss_on_push boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE org_rules
    DROP COLUMN min_approvals,
    DROP COLUMN dismiss_on_push;
