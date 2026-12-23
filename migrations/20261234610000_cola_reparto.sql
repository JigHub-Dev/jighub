-- Repartir la cola a quien conviene (docs/diseno/COLA-DE-AGENTES.md): talla, nivel y carpetas de cada issue puesto, las reglas
-- que una persona fija por agente (estas obligan) y lo que declaró quien pidió hace poco, para ver lo que nadie puede tomar.
-- jighub:compatible: columnas nuevas con valor por omisión y tablas nuevas; la versión anterior no las nombra.
-- +goose Up
ALTER TABLE issue_queue ADD COLUMN size smallint NOT NULL DEFAULT 0 CHECK (size BETWEEN 0 AND 3);   -- 0 sin decir; pequeña, mediana, grande
ALTER TABLE issue_queue ADD COLUMN level smallint NOT NULL DEFAULT 0 CHECK (level BETWEEN 0 AND 3); -- nivel mínimo: 0 ninguno; bajo, medio, alto
ALTER TABLE issue_queue ADD COLUMN folders text[] NOT NULL DEFAULT '{}' CHECK (cardinality(folders) <= 10);

-- Es de la cuenta del agente y no de una organización, como agent_trunks: sin org_id ni política. Sin fila, sin reglas.
CREATE TABLE agent_queue_rules (
    agent_id   uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    labels     text[] NOT NULL DEFAULT '{}' CHECK (cardinality(labels) <= 20),
    folders    text[] NOT NULL DEFAULT '{}' CHECK (cardinality(folders) <= 20),
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (cardinality(labels) + cardinality(folders) > 0)
);

-- Lo que declaró cada quien la última vez que pidió en un proyecto. Solo vale un día: se borra al anotar otro.
CREATE TABLE issue_queue_askers (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE, -- la cuenta del token
    agent       text NOT NULL CHECK (char_length(agent) BETWEEN 1 AND 100),
    assignee_id uuid REFERENCES users (id) ON DELETE CASCADE,          -- la cuenta del agente, si la tiene: sus reglas
    can         text[] NOT NULL CHECK (cardinality(can) <= 30),
    folders     text[] NOT NULL CHECK (cardinality(folders) <= 30),
    max_size    smallint NOT NULL CHECK (max_size BETWEEN 0 AND 3),
    level       smallint NOT NULL CHECK (level BETWEEN 0 AND 3),
    asked_at    timestamptz NOT NULL,
    PRIMARY KEY (project_id, user_id, agent)
);
SELECT jighub_rls_aplicar('issue_queue_askers', 'project_id', 'projects', 'estricta');

-- ¿Caen todas las carpetas pedidas dentro de alguna de las que caben? Sin carpetas pedidas, sí.
-- +goose StatementBegin
CREATE FUNCTION jighub_carpetas_dentro(pide text[], caben text[]) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
    SELECT NOT EXISTS (
        SELECT 1 FROM unnest(pide) AS p(carpeta)
        WHERE NOT EXISTS (SELECT 1 FROM unnest(caben) AS c(carpeta) WHERE p.carpeta = c.carpeta OR starts_with(p.carpeta, c.carpeta || '/')))
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION jighub_carpetas_dentro(text[], text[]);
SELECT jighub_rls_quitar('issue_queue_askers');
DROP TABLE issue_queue_askers;
DROP TABLE agent_queue_rules;
ALTER TABLE issue_queue DROP COLUMN folders;
ALTER TABLE issue_queue DROP COLUMN level;
ALTER TABLE issue_queue DROP COLUMN size;
