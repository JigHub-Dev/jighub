-- +goose Up
-- jighub:compatible: tabla nueva; la versión anterior no la lee ni la escribe.
-- Topes de cosas abiertas a la vez que quien dirige una organización pone, para todos sus proyectos juntos, a quien no es del
-- proyecto (docs/diseno/COMUNIDAD.md §6.3). Se suman a los de cada proyecto. 0 o sin fila = sin tope: nadie queda limitado hasta
-- que una persona lo ponga.
SELECT set_config('jighub.bypass', 'on', true);

CREATE TABLE org_open_caps (
    org_id               uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    open_issues_max      integer NOT NULL DEFAULT 0 CHECK (open_issues_max BETWEEN 0 AND 1000),
    open_proposals_max   integer NOT NULL DEFAULT 0 CHECK (open_proposals_max BETWEEN 0 AND 1000),
    open_discussions_max integer NOT NULL DEFAULT 0 CHECK (open_discussions_max BETWEEN 0 AND 1000),
    updated_by           uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at           timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('org_open_caps', NULL, NULL, 'estricta');

-- +goose Down
-- jighub:corte: se pierden los topes puestos en las organizaciones.
SELECT set_config('jighub.bypass', 'on', true);
SELECT jighub_rls_quitar('org_open_caps');
DROP TABLE org_open_caps;
