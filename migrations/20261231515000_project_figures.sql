-- +goose Up
-- Cifras de la tarjeta de un proyecto (community cardSelect) que salen de recorrer su tronco y sus corridas. Derivada: la
-- rehace gallery.Refresh de una vez (un solo INSERT, o queda la anterior) y solo se lee si es del @N indexado y de hace menos de
-- dos horas; si no, la tarjeta se calcula en el momento. Quién ve cada proyecto se decide al leer.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
CREATE TABLE project_figures (
    project_id  uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    tip         bigint      NOT NULL,
    lands       bigint      NOT NULL,
    reverts     bigint      NOT NULL,
    reviewed    bigint      NOT NULL,
    runs        bigint      NOT NULL,
    runs_ok     bigint      NOT NULL,
    last_ok_ms  bigint,
    computed_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_figures', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_figures');
DROP TABLE project_figures;
