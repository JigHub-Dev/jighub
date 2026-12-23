-- +goose Up
-- El tráfico de un proyecto («Tráfico», como Insights > Traffic de GitHub). Aquí solo hay cifras por día: ni IP, ni agente de
-- usuario, ni cookie, ni cuenta. La sal del día y las huellas con las que se cuentan los visitantes únicos viven solo en la
-- memoria del proceso (internal/trafico) y nunca llegan a la base ni a sus respaldos. Lo de más de 14 días se borra.
-- Solo tablas nuevas: la versión anterior no las conoce.
CREATE TABLE traffic_days (
    project_id uuid   NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    day        date   NOT NULL,
    views      bigint NOT NULL DEFAULT 0 CHECK (views >= 0),
    visitors   bigint NOT NULL DEFAULT 0 CHECK (visitors >= 0),
    PRIMARY KEY (project_id, day)
);
CREATE INDEX traffic_days_day_idx ON traffic_days (day);
SELECT jighub_rls_aplicar('traffic_days', 'project_id', 'projects', 'estricta');

-- Páginas del proyecto (ruta dentro de él, sin consulta) y dominios de procedencia (solo el dominio). El nombre vacío es
-- «otras»: lo que no cabe en el tope de nombres distintos por proyecto y día.
CREATE TABLE traffic_items (
    project_id uuid   NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    day        date   NOT NULL,
    kind       text   NOT NULL CHECK (kind IN ('page', 'referrer')),
    name       text   NOT NULL CHECK (octet_length(name) <= 200),
    views      bigint NOT NULL CHECK (views > 0),
    PRIMARY KEY (project_id, day, kind, name)
);
CREATE INDEX traffic_items_day_idx ON traffic_items (day);
SELECT jighub_rls_aplicar('traffic_items', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE traffic_items;
DROP TABLE traffic_days;
