-- +goose Up
-- Facetas de Explorar: lo que se calcula de un proyecto para poder filtrarlo sin leer su tronco en cada visita.
-- Una fila por proyecto, derivada y reconstruible: la rehace `index.RefreshFacets` cuando el índice de rutas avanza
-- (internal/index/facetas.go). Sin fila, el proyecto aún no está calculado y no entra en los filtros de lenguaje ni de licencia.
--   languages  los lenguajes que pesan al menos el 10 % del tronco (los de community.LanguagesOf), el mayor primero.
--   license    SPDX si el archivo de licencia de la raíz es ese texto; 'otra' si se parece pero cambia o es propia; '' si no hay.
--   tip        el último @N del índice de rutas con el que se calculó (para no repetirlo si no cambió).
CREATE TABLE project_facets (
    project_id  uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    tip         bigint      NOT NULL DEFAULT 0,
    languages   text[]      NOT NULL DEFAULT '{}',
    license     text        NOT NULL DEFAULT '',
    computed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX project_facets_languages_idx ON project_facets USING gin (languages);
CREATE INDEX project_facets_license_idx ON project_facets (license);

-- Aislamiento por organización (docs/CUENTAS-Y-PERMISOS.md «Tabla nueva»).
SELECT jighub_rls_aplicar('project_facets', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_facets');
DROP TABLE project_facets;
