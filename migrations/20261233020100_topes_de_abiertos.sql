-- +goose Up
-- Topes de cosas abiertas a la vez que quien mantiene un proyecto pone a quien no es del proyecto (docs/diseno/COMUNIDAD.md §6.3).
-- 0 = sin tope: los proyectos que ya existen quedan como estaban.
ALTER TABLE project_interaction
    ADD COLUMN open_issues_max      integer NOT NULL DEFAULT 0 CHECK (open_issues_max BETWEEN 0 AND 1000),
    ADD COLUMN open_proposals_max   integer NOT NULL DEFAULT 0 CHECK (open_proposals_max BETWEEN 0 AND 1000),
    ADD COLUMN open_discussions_max integer NOT NULL DEFAULT 0 CHECK (open_discussions_max BETWEEN 0 AND 1000);

-- +goose Down
ALTER TABLE project_interaction
    DROP COLUMN open_issues_max,
    DROP COLUMN open_proposals_max,
    DROP COLUMN open_discussions_max;
