-- Parar el enjambre (docs/diseno/PARAR-EL-ENJAMBRE.md): un proyecto entero o los agentes de una persona dejan de actuar.
-- Leen y preguntan; no toman de la cola, no entran, no proponen ni lanzan.
-- jighub:compatible: tabla nueva y columnas que admiten NULL o traen valor por defecto; la versión anterior no las lee ni escribe.
-- +goose Up
CREATE TABLE project_halts (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    halted_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    reason     text NOT NULL DEFAULT '' CHECK (char_length(reason) <= 300),
    halted_at  timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_halts', 'project_id', 'projects', 'estricta');

ALTER TABLE users ADD COLUMN halted_at timestamptz;
ALTER TABLE users ADD COLUMN halted_by uuid; -- sin clave ajena, como paused_by: solo dice quién fue
ALTER TABLE users ADD COLUMN halt_reason text NOT NULL DEFAULT '' CHECK (char_length(halt_reason) <= 300);

-- +goose Down
ALTER TABLE users DROP COLUMN halt_reason;
ALTER TABLE users DROP COLUMN halted_by;
ALTER TABLE users DROP COLUMN halted_at;
SELECT jighub_rls_quitar('project_halts');
DROP TABLE project_halts;
