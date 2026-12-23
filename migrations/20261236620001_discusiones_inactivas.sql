-- +goose Up
-- jighub:compatible: tabla nueva y vacía; sin filas no se cierra ni se avisa nada.
-- Cierre de discusiones sin actividad (community/inactivas.go). Sin fila, apagado. updated_at cuenta: solo valen los avisos
-- dados desde el último cambio de plazos, así que volver a encenderlo avisa otra vez antes de cerrar.
CREATE TABLE discussion_stale_settings (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    days       integer NOT NULL DEFAULT 60 CHECK (days BETWEEN 1 AND 365),
    close_days integer NOT NULL DEFAULT 14 CHECK (close_days BETWEEN 1 AND 365),
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('discussion_stale_settings', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('discussion_stale_settings');
DROP TABLE discussion_stale_settings;
