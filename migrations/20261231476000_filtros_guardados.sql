-- +goose Up
-- Filtros guardados de issues (docs/diseno/FILTROS-GUARDADOS.md): búsquedas con nombre de un proyecto, propias o compartidas, y
-- el aviso opcional de lo nuevo que entra en una. Los topes por proyecto y persona los aplica internal/issues.

CREATE TABLE issue_filters (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    -- NULL: compartido con el proyecto (lo cambia quien hace triaje). Con dueño: solo suyo.
    owner_id   uuid REFERENCES users (id) ON DELETE CASCADE,
    name       text NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 60),
    search     text NOT NULL CHECK (char_length(search) BETWEEN 1 AND 500),
    pinned     boolean NOT NULL DEFAULT false,
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
-- Un nombre por lista (sin mirar mayúsculas): la compartida del proyecto y la de cada persona.
CREATE UNIQUE INDEX issue_filters_shared_name_idx ON issue_filters (project_id, lower(name)) WHERE owner_id IS NULL;
CREATE UNIQUE INDEX issue_filters_owner_name_idx ON issue_filters (project_id, owner_id, lower(name)) WHERE owner_id IS NOT NULL;
CREATE INDEX issue_filters_owner_idx ON issue_filters (owner_id) WHERE owner_id IS NOT NULL;

-- Quién quiere aviso de qué filtro. seen son los números que ya entraron alguna vez (nunca texto): cada issue avisa una vez.
CREATE TABLE issue_filter_alerts (
    filter_id   uuid NOT NULL REFERENCES issue_filters (id) ON DELETE CASCADE,
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    seen        integer[] NOT NULL DEFAULT '{}',
    -- false: la búsqueda cambió; la pasada siguiente anota lo que ya cumple sin avisar.
    ready       boolean NOT NULL DEFAULT true,
    -- El filtro pasó del tope de resultados: en pausa.
    too_broad   boolean NOT NULL DEFAULT false,
    round       integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    checked_at  timestamptz NOT NULL DEFAULT now(),
    notified_at timestamptz,
    PRIMARY KEY (filter_id, user_id)
);
CREATE INDEX issue_filter_alerts_checked_idx ON issue_filter_alerts (checked_at);
CREATE INDEX issue_filter_alerts_user_idx ON issue_filter_alerts (user_id, project_id);

SELECT jighub_rls_aplicar('issue_filters', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('issue_filter_alerts', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('issue_filter_alerts');
SELECT jighub_rls_quitar('issue_filters');
DROP TABLE issue_filter_alerts;
DROP TABLE issue_filters;
