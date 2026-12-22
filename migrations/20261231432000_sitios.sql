-- +goose Up
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- El sitio web de un proyecto (docs/diseno/SITIOS.md): qué carpeta del tronco se sirve en el dominio de sitios, cuándo se
-- publica y con qué etiqueta de host. blocked_at es el apagado de la administración de la instalación: mientras esté, no se
-- sirve ni se vuelve a encender. No guarda archivos: se leen de jig.
CREATE TABLE project_sites (
    project_id     uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    label          text NOT NULL,
    folder         text NOT NULL DEFAULT '',
    mode           text NOT NULL DEFAULT 'verde',
    enabled        boolean NOT NULL DEFAULT true,
    enabled_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    enabled_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    blocked_at     timestamptz,
    blocked_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    blocked_reason text NOT NULL DEFAULT '',
    CONSTRAINT project_sites_label_key UNIQUE (label),
    CONSTRAINT project_sites_mode_check CHECK (mode IN ('tronco', 'verde')),
    CONSTRAINT project_sites_folder_check CHECK (length(folder) <= 500)
);
SELECT jighub_rls_aplicar('project_sites', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_sites');
DROP TABLE project_sites;
