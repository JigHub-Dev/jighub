-- +goose Up
-- Galería del inicio (`/`): lo que se calcula de un proyecto para pintar su tarjeta sin leer su tronco en cada visita, y la
-- portada que suba quien mantiene.
-- project_gallery es derivada y reconstruible: la rehace `gallery.Refresh` cuando el índice de rutas avanza o la fila tiene más
-- de una hora (la puntuación decae con el tiempo). Para forzarla: `UPDATE project_gallery SET tip = -1, computed_at = 'epoch'`.
--   summary     primera frase del README en texto plano (hasta 160 caracteres); '' si no hay.
--   image       primera imagen útil del README: URL https de fuera o ruta dentro del repositorio en el @N `tip`; '' si no hay.
--   changed_at  último land; NULL sin ninguno.
--   score       community.Rank del momento del cálculo.
--   sunk        sin ningún land, o la última corrida del verificador salió en rojo: va al final de la galería.
CREATE TABLE project_gallery (
    project_id  uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    summary     text             NOT NULL DEFAULT '',
    image       text             NOT NULL DEFAULT '',
    changed_at  timestamptz,
    score       double precision NOT NULL DEFAULT 0,
    sunk        boolean          NOT NULL DEFAULT true,
    tip         bigint           NOT NULL DEFAULT 0,
    computed_at timestamptz      NOT NULL DEFAULT now()
);
CREATE INDEX project_gallery_movimiento_idx ON project_gallery (sunk, score DESC);

-- Portada subida en los ajustes: siempre un JPEG recodificado por jighub. `version` cambia con el contenido (va en la URL).
CREATE TABLE project_covers (
    project_id  uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    mime        text        NOT NULL,
    data        bytea       NOT NULL,
    version     text        NOT NULL,
    uploaded_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    uploaded_at timestamptz NOT NULL DEFAULT now()
);

-- Aislamiento por organización (docs/CUENTAS-Y-PERMISOS.md «Tabla nueva»).
SELECT jighub_rls_aplicar('project_gallery', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('project_covers', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_covers');
SELECT jighub_rls_quitar('project_gallery');
DROP TABLE project_covers;
DROP TABLE project_gallery;
